package client_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/umpty/sendroom/internal/api"
	"github.com/umpty/sendroom/internal/assert"
	"github.com/umpty/sendroom/internal/client"
	"github.com/umpty/sendroom/internal/format"
	"github.com/umpty/sendroom/internal/vault"
)

const (
	megabyte = 1 << 20
	name     = "a file.bin"
)

var errStop = errors.New("stop")

// place is a server with a client and a directory with files.
type place struct {
	vault  *vault.Vault
	data   string
	server *httptest.Server
	client *client.Client
	key    string
	files  string
	states string

	// answer can stand in front of the server.
	answer atomic.Pointer[http.HandlerFunc]
}

func newPlace(t *testing.T) *place {
	t.Helper()

	made := &place{data: t.TempDir(), files: t.TempDir(), states: t.TempDir()}
	log := slog.New(slog.DiscardHandler)
	made.vault = assert.Must(vault.Open(&vault.Options{Directory: made.data, Now: time.Now, Log: log}))(t)
	made.key = assert.Must(made.vault.Keys.Add("me"))(t)

	behind := api.New(&api.Options{Vault: made.vault, Longest: 24 * time.Hour, Now: time.Now, Log: log})
	made.server = httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if front := made.answer.Load(); front != nil {
			(*front)(writer, request)

			return
		}

		behind.ServeHTTP(writer, request)
	}))
	made.client = assert.Must(client.New(made.server.URL, &client.Options{Patience: time.Minute}))(t)

	t.Cleanup(func() {
		made.server.CloseClientConnections()
		made.server.Close()
		assert.OK(t, made.vault.Close())
	})

	return made
}

// write makes a file that looks different everywhere.
func write(t *testing.T, path string, size int) {
	t.Helper()
	assert.OK(t, os.MkdirAll(filepath.Dir(path), 0o700))

	content := make([]byte, size)
	source := rand.NewChaCha8([32]byte{byte(size)}) //nolint:gosec // any number will do
	assert.Must(source.Read(content))(t)
	assert.OK(t, os.WriteFile(path, content, 0o600))
}

func gather(t *testing.T, names ...string) []client.Source {
	t.Helper()

	return assert.Must(client.Gather(names))(t).Files
}

func (p *place) sending(t *testing.T, names ...string) *client.Sending {
	t.Helper()

	return &client.Sending{Files: gather(t, names...), Key: p.key, Keep: time.Hour, States: p.states}
}

func (p *place) get(t *testing.T, link *format.Link, password string) string {
	t.Helper()

	target := t.TempDir()
	received := assert.Must(p.client.Open(t.Context(), link, password, ""))(t)
	assert.OK(t, received.Save(t.Context(), target, func(int64, int64) {}))

	return target
}

// same compares two directories, with the names, the content and the times.
func same(t *testing.T, got, want string) {
	t.Helper()

	list := func(root string) map[string]string {
		found := map[string]string{}

		assert.OK(t, filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
			assert.OK(t, err)

			if entry.IsDir() {
				return nil
			}

			content := assert.Must(os.ReadFile(path))(t) //nolint:gosec // it is in a directory of the test
			info := assert.Must(entry.Info())(t)
			found[assert.Must(filepath.Rel(root, path))(t)] = vault.Hash(string(content)) + info.ModTime().UTC().Truncate(time.Second).String()

			return nil
		}))

		return found
	}

	assert.Equal(t, "files", list(got), list(want))
}

func TestFilesArriveAsTheyWere(t *testing.T) {
	t.Parallel()

	room := newPlace(t)
	tree := filepath.Join(room.files, "tree")

	for path, size := range map[string]int{
		"tree/empty": 0, "tree/small": 1, "tree/sub/chunk": format.ChunkSize, "tree/sub/more/large.bin": 20*megabyte + 5, "tree/\u00e9 \u4e2d.txt": 100, "tree/z-empty": 0,
	} {
		write(t, filepath.Join(room.files, path), size)
	}

	old := time.Date(2001, 2, 3, 4, 5, 6, 0, time.UTC)
	assert.OK(t, os.Chtimes(filepath.Join(tree, "small"), old, old))

	var steps []int64

	wanted := room.sending(t, tree)
	wanted.Progress = func(done, _ int64) { steps = append(steps, done) }
	sent := assert.Must(room.client.Send(t.Context(), wanted))(t)

	assert.Equal(t, "files", sent.Files, 6)
	assert.True(t, "it shows how far it is", len(steps) > 10 && slices.IsSorted(steps) && steps[len(steps)-1] == sent.Size)
	same(t, room.get(t, sent.Link, ""), room.files)
	assert.Equal(t, "nothing is remembered", len(assert.Must(os.ReadDir(room.states))(t)), 0)

	link := *sent.Link
	link.Secret = format.NewSecret()
	_, err := room.client.Open(t.Context(), &link, "", "")
	assert.True(t, "another secret opens nothing", client.Is(err, api.TypeDenied))
}

func TestAPasswordIsNeededBesidesTheLink(t *testing.T) {
	t.Parallel()

	room := newPlace(t)
	write(t, filepath.Join(room.files, name), 10)

	wanted := room.sending(t, filepath.Join(room.files, name))
	wanted.Password = "correct horse"
	sent := assert.Must(room.client.Send(t.Context(), wanted))(t)
	assert.True(t, "the link says so", sent.Link.Password)

	for _, wrong := range []string{"", "correct hors"} {
		_, err := room.client.Open(t.Context(), sent.Link, wrong, "")
		assert.True(t, "wrong password", client.Is(err, api.TypeTyped))
	}

	same(t, room.get(t, sent.Link, "correct horse"), room.files)

	for range 10 {
		_, err := room.client.Open(t.Context(), sent.Link, "", "")
		if client.Is(err, api.TypeGuesses) {
			return
		}
	}

	t.Error("somebody can try passwords for ever")
}

// pass copies some bytes and hangs up.
func pass(t *testing.T, to, from net.Conn, most int64) {
	t.Helper()

	if count, err := io.CopyN(to, from, most); err != nil && count > most {
		t.Error("more than there is")
	}

	assert.Close(t, to)
	assert.Close(t, from)
}

// cutting is a proxy that ends each connection after some bytes.
func cutting(t *testing.T, target string, after func() int64) string {
	t.Helper()

	listener := assert.Must((&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0"))(t)

	var work sync.WaitGroup

	work.Go(func() {
		for {
			outside, err := listener.Accept()
			if err != nil {
				return
			}

			work.Go(func() {
				inside, err := (&net.Dialer{}).DialContext(t.Context(), "tcp", target)
				if err != nil {
					assert.Close(t, outside)

					return
				}

				var way sync.WaitGroup

				left := after()

				way.Go(func() {
					pass(t, inside, outside, left)
				})
				way.Go(func() {
					pass(t, outside, inside, left)
				})
				way.Wait()
			})
		}
	})
	t.Cleanup(func() {
		assert.Close(t, listener)
		work.Wait()
	})

	return "http://" + listener.Addr().String()
}

func TestATransferSurvivesBrokenConnections(t *testing.T) {
	t.Parallel()

	room := newPlace(t)
	write(t, filepath.Join(room.files, name), 20*megabyte+123)

	var retries atomic.Int64

	between := cutting(t, room.server.Listener.Addr().String(), func() int64 { return 3*megabyte + rand.N(int64(4*megabyte)) }) //nolint:gosec // any number will do
	weak := assert.Must(client.New(between, &client.Options{Patience: time.Minute, Retry: func(error, time.Duration) { retries.Add(1) }}))(t)

	wanted := room.sending(t, filepath.Join(room.files, name))
	sent := assert.Must(weak.Send(t.Context(), wanted))(t)
	uploads := retries.Load()
	assert.True(t, "the upload was cut", uploads > 2)

	target := t.TempDir()
	received := assert.Must(weak.Open(t.Context(), sent.Link, "", ""))(t)
	assert.OK(t, received.Save(t.Context(), target, func(int64, int64) {}))
	assert.True(t, "the download was cut", retries.Load() > uploads+1)
	same(t, target, room.files)

	used := assert.Must(room.client.Transfers(t.Context(), room.key))(t)[0].Used
	assert.Equal(t, "it is one download", used, 1)
}

// stopAt ends a context when a transfer is so far.
func stopAt(t *testing.T, enough int64) (ctx context.Context, progress func(done, all int64)) {
	t.Helper()

	stopped, cancel := context.WithCancelCause(t.Context())
	t.Cleanup(func() { cancel(nil) })

	return stopped, func(done, _ int64) {
		if done >= enough {
			cancel(errStop)
		}
	}
}

func TestAnUploadGoesOnInAnotherRun(t *testing.T) {
	t.Parallel()

	room := newPlace(t)
	path := filepath.Join(room.files, name)
	write(t, path, 36*megabyte)

	wanted := room.sending(t, path)
	ctx, progress := stopAt(t, 18*megabyte)
	wanted.Progress = progress
	_, err := room.client.Send(ctx, wanted)
	assert.Is(t, "stopped", err, errStop)

	first := assert.Must(room.client.Transfers(t.Context(), room.key))(t)
	assert.True(t, "a part arrived", first[0].Received > megabyte && !first[0].Complete())

	other := room.sending(t, path)
	other.Downloads = 3
	another := assert.Must(room.client.Send(t.Context(), other))(t)
	assert.True(t, "other settings make another transfer", another.ID != first[0].ID)

	var from int64

	again := room.sending(t, path)
	again.Continued = func(done, _ int64) { from = done }
	sent := assert.Must(room.client.Send(t.Context(), again))(t)
	assert.Equal(t, "the same transfer", sent.ID, first[0].ID)
	assert.True(t, "from where it was", from >= first[0].Received)
	same(t, room.get(t, sent.Link, ""), room.files)
	assert.Equal(t, "nothing is remembered", len(assert.Must(os.ReadDir(room.states))(t)), 0)
}

func TestAChangedFileIsNeverSealedWithTheSameNumbers(t *testing.T) {
	t.Parallel()

	room := newPlace(t)
	path := filepath.Join(room.files, name)
	write(t, path, 36*megabyte)

	info := assert.Must(os.Stat(path))(t)
	wanted := room.sending(t, path)
	ctx, progress := stopAt(t, 18*megabyte)
	wanted.Progress = progress
	_, err := room.client.Send(ctx, wanted)
	assert.Is(t, "stopped", err, errStop)

	first := assert.Must(room.client.Transfers(t.Context(), room.key))(t)

	// Another content with the same size and the same time, in the piece that was on its way.
	file := assert.Must(os.OpenFile(path, os.O_WRONLY, 0))(t) //nolint:gosec // it is in a directory of the test
	assert.Must(file.WriteAt([]byte("other"), first[0].Received))(t)
	assert.OK(t, file.Close())
	assert.OK(t, os.Chtimes(path, info.ModTime(), info.ModTime()))

	_, err = room.client.Send(t.Context(), room.sending(t, path))
	assert.True(t, "it is refused", err != nil && strings.Contains(err.Error(), "changed"))
	assert.Equal(t, "and deleted", len(assert.Must(room.client.Transfers(t.Context(), room.key))(t)), 0)

	sent := assert.Must(room.client.Send(t.Context(), room.sending(t, path)))(t)
	assert.True(t, "the next one is new", sent.ID != first[0].ID)
}

func TestAFileThatChangesWhileItIsSentIsNoticed(t *testing.T) {
	t.Parallel()

	for what, change := range map[string]func(path string) error{
		"longer":  func(path string) error { return os.Truncate(path, 30*megabyte) },
		"shorter": func(path string) error { return os.Truncate(path, 18*megabyte) },
		"touched": func(path string) error { return os.Chtimes(path, time.Time{}, time.Unix(1e9, 0)) },
	} {
		room := newPlace(t)
		path := filepath.Join(room.files, name)
		write(t, path, 20*megabyte)

		wanted := room.sending(t, path)
		once := sync.OnceValue(func() error { return change(path) })
		wanted.Progress = func(int64, int64) { assert.OK(t, once()) }
		_, err := room.client.Send(t.Context(), wanted)
		assert.Is(t, what, err, client.ErrChanged)
		assert.Equal(t, "nothing stays", len(assert.Must(room.client.Transfers(t.Context(), room.key))(t)), 0)
	}
}

func TestADownloadGoesOnInAnotherRun(t *testing.T) {
	t.Parallel()

	room := newPlace(t)
	write(t, filepath.Join(room.files, "a"), 3*megabyte)
	write(t, filepath.Join(room.files, "b"), 0)
	write(t, filepath.Join(room.files, "c"), 75*megabyte)
	write(t, filepath.Join(room.files, "d"), 5)

	wanted := room.sending(t, filepath.Join(room.files, "a"), filepath.Join(room.files, "b"), filepath.Join(room.files, "c"), filepath.Join(room.files, "d"))
	wanted.Downloads = 1
	sent := assert.Must(room.client.Send(t.Context(), wanted))(t)

	target := t.TempDir()
	received := assert.Must(room.client.Open(t.Context(), sent.Link, "", ""))(t)
	ctx, progress := stopAt(t, 72*megabyte)
	assert.Is(t, "stopped", received.Save(ctx, target, progress), errStop)
	assert.Equal(t, "no file has its name", len(assert.Must(filepath.Glob(filepath.Join(target, "[a-z]*")))(t)), 0)

	first := int64(-1)

	// The ticket was written down before the server counted it, and with it nobody can hold up the download.
	ticket := client.Ticket(target, sent.ID)
	assert.True(t, "there is a ticket", ticket != "" && client.Ticket(t.TempDir(), sent.ID) == "")

	for number := range 101 {
		request := assert.Must(http.NewRequestWithContext(t.Context(), http.MethodGet, room.server.URL+api.Prefix+"transfers/"+sent.ID, http.NoBody))(t)
		request.Header.Set("X-Forwarded-For", "198.51.100."+strconv.Itoa(number))
		request.Header.Set("Authorization", "Bearer "+assert.Must(sent.Link.Secret.Room(""))(t).Link+".x")

		response, err := http.DefaultClient.Do(request)
		assert.OK(t, err)
		assert.OK(t, response.Body.Close())
	}

	_, err := room.client.Open(t.Context(), sent.Link, "", "")
	assert.True(t, "without the ticket it is held up", client.Is(err, api.TypeGuesses))

	received = assert.Must(room.client.Open(t.Context(), sent.Link, "", ticket))(t)
	assert.OK(t, received.Save(t.Context(), target, func(done, _ int64) {
		if first < 0 {
			first = done
		}
	}))
	assert.True(t, "it did not start again", first > 60*megabyte)
	same(t, target, room.files)
	assert.Equal(t, "nothing else is there", len(assert.Must(os.ReadDir(target))(t)), 4)
	assert.Equal(t, "the only download was used", len(assert.Must(room.client.Transfers(t.Context(), room.key))(t)), 0)
	assert.True(t, "it knows that it has them", client.Saved(target, received))
	assert.True(t, "and when it does not", !client.Saved(t.TempDir(), received))

	// A run that was killed at its very end.
	work := filepath.Join(target, ".sendroom-"+sent.ID)
	assert.OK(t, os.Mkdir(work, 0o700))
	write(t, filepath.Join(work, "state.json"), 5)
	assert.OK(t, received.Tidy(target))
	assert.OK(t, received.Tidy(target))
	assert.Equal(t, "nothing else is there", len(assert.Must(os.ReadDir(target))(t)), 4)
}

// The server may have counted a download whose answer never came.
func TestTheTicketIsWrittenDownFirst(t *testing.T) {
	t.Parallel()

	room := newPlace(t)
	write(t, filepath.Join(room.files, name), 10)

	wanted := room.sending(t, filepath.Join(room.files, name))
	wanted.Downloads = 1
	sent := assert.Must(room.client.Send(t.Context(), wanted))(t)
	received := assert.Must(room.client.Open(t.Context(), sent.Link, "", ""))(t)
	target := t.TempDir()
	tickets := make(chan string, 1)

	refuse := http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		tickets <- client.Ticket(target, sent.ID)

		writer.WriteHeader(http.StatusInternalServerError)
	})
	room.answer.Store(&refuse)
	assert.True(t, "refused", received.Save(t.Context(), target, func(int64, int64) {}) != nil)
	assert.True(t, "the ticket was there", <-tickets != "")
}

func TestNothingIsWrittenOver(t *testing.T) {
	t.Parallel()

	room := newPlace(t)
	write(t, filepath.Join(room.files, "d", "x"), 100)
	write(t, filepath.Join(room.files, "d", "y"), 100)

	sent := assert.Must(room.client.Send(t.Context(), room.sending(t, filepath.Join(room.files, "d"))))(t)
	received := assert.Must(room.client.Open(t.Context(), sent.Link, "", ""))(t)

	target := t.TempDir()
	assert.OK(t, os.Mkdir(filepath.Join(target, "d"), 0o700))
	assert.OK(t, os.WriteFile(filepath.Join(target, "d", "y"), []byte("mine"), 0o600))

	err := received.Save(t.Context(), target, func(int64, int64) {})
	assert.True(t, "it says which", err != nil && strings.Contains(err.Error(), "d/y"))
	assert.Equal(t, "mine", string(assert.Must(os.ReadFile(filepath.Join(target, "d", "y")))(t)), "mine") //nolint:gosec // it is in a directory of the test
	assert.Equal(t, "nothing else is there", len(assert.Must(os.ReadDir(target))(t)), 1)
	assert.Equal(t, "it was not counted", assert.Must(room.client.Transfers(t.Context(), room.key))(t)[0].Used, 0)

	// One that comes while the files arrive.
	second := t.TempDir()
	err = received.Save(t.Context(), second, func(int64, int64) {
		assert.OK(t, os.WriteFile(filepath.Join(second, "d"), []byte("mine"), 0o600))
	})
	assert.True(t, "it says so", err != nil)
	assert.Equal(t, "mine", string(assert.Must(os.ReadFile(filepath.Join(second, "d")))(t)), "mine") //nolint:gosec // it is in a directory of the test
}

func TestAServerCannotChangeWhatWasSent(t *testing.T) {
	t.Parallel()

	const chunk = format.SealedChunk

	for what, change := range map[string]func(sealed []byte, start int) []byte{
		"a changed byte":   func(sealed []byte, start int) []byte { sealed[start+chunk+7] ^= 1; return sealed },
		"a changed header": func(sealed []byte, start int) []byte { sealed[start-20] ^= 1; return sealed },
		"swapped chunks": func(sealed []byte, start int) []byte {
			first := slices.Clone(sealed[start : start+chunk])
			copy(sealed[start:], sealed[start+chunk:start+2*chunk])
			copy(sealed[start+chunk:], first)

			return sealed
		},
		"a repeated chunk": func(sealed []byte, start int) []byte {
			copy(sealed[start+chunk:start+2*chunk], sealed[start:start+chunk])

			return sealed
		},
		"zeros":           func(sealed []byte, start int) []byte { clear(sealed[start+2*chunk : start+3*chunk]); return sealed },
		"a changed end":   func(sealed []byte, _ int) []byte { sealed[len(sealed)-1] ^= 1; return sealed },
		"a changed list":  func(sealed []byte, _ int) []byte { sealed[5000] ^= 1; return sealed },
		"a missing chunk": func(sealed []byte, start int) []byte { return slices.Delete(sealed, start+chunk, start+2*chunk) },
	} {
		room := newPlace(t)
		write(t, filepath.Join(room.files, name), 10*format.ChunkSize)

		sent := assert.Must(room.client.Send(t.Context(), room.sending(t, filepath.Join(room.files, name))))(t)
		path := filepath.Join(room.data, "transfers", sent.ID, "content")
		sealed := assert.Must(os.ReadFile(path))(t) //nolint:gosec // it is in a directory of the test
		start := len(sealed) - 10*chunk
		assert.OK(t, os.WriteFile(path, change(sealed, start), 0o600))

		target := t.TempDir()

		received, err := assert.Must(client.New(room.server.URL, &client.Options{Patience: time.Second}))(t).Open(t.Context(), sent.Link, "", "")
		if err == nil {
			err = received.Save(t.Context(), target, func(int64, int64) {})
		}

		assert.True(t, what+" is noticed", err != nil)
		assert.Equal(t, what+": no file has its name", len(assert.Must(filepath.Glob(filepath.Join(target, "[a-z]*")))(t)), 0)

		if what != "a missing chunk" {
			assert.Is(t, what, err, format.ErrDamage)
			assert.Equal(t, what+": nothing stays", len(assert.Must(os.ReadDir(target))(t)), 0)
		}
	}
}

func TestAListThatDoesNotFitTheFiles(t *testing.T) {
	t.Parallel()

	room := newPlace(t)
	write(t, filepath.Join(room.files, name), 10*format.ChunkSize)

	sent := assert.Must(room.client.Send(t.Context(), room.sending(t, filepath.Join(room.files, name))))(t)
	received := assert.Must(room.client.Open(t.Context(), sent.Link, "", ""))(t)
	target := t.TempDir()

	received.Index.Files[0].Size *= 2
	assert.Is(t, "more than was sent", received.Save(t.Context(), target, func(int64, int64) {}), format.ErrDamage)

	received.Index.Files[0].Size = 1
	assert.Is(t, "less than was sent", received.Save(t.Context(), target, func(int64, int64) {}), format.ErrDamage)

	inside := filepath.Join(target, "new", "one")
	assert.Is(t, "into a new directory", received.Save(t.Context(), inside, func(int64, int64) {}), format.ErrDamage)

	received.Index.Files[0].Size = 1 << 60
	err := received.Save(t.Context(), target, func(int64, int64) {})
	assert.True(t, "more than there is room for", err != nil && strings.Contains(err.Error(), "no room"))
	assert.Equal(t, "nothing stays", len(assert.Must(os.ReadDir(target))(t)), 0)
}

func TestAnAnswerAboutAnotherTransferIsNoSuccess(t *testing.T) {
	t.Parallel()

	room := newPlace(t)
	write(t, filepath.Join(room.files, name), 10)

	behind := assert.Must(url.Parse(room.server.URL))(t)

	for what, change := range map[string]func(*api.Transfer){
		"another name": func(answer *api.Transfer) { answer.ID = format.NewID() },
		"another size": func(answer *api.Transfer) { answer.Size++; answer.Received++ },
	} {
		front := httptest.NewServer(&httputil.ReverseProxy{
			Rewrite: func(request *httputil.ProxyRequest) { request.SetURL(behind) },
			ModifyResponse: func(response *http.Response) error {
				if response.Request.Method != http.MethodPatch {
					return nil
				}

				var transfer api.Transfer
				assert.OK(t, json.NewDecoder(response.Body).Decode(&transfer))
				change(&transfer)

				content := assert.Must(json.Marshal(transfer))(t)
				response.Body = io.NopCloser(bytes.NewReader(content))
				response.ContentLength = int64(len(content))
				response.Header.Del("Content-Length")

				return nil
			},
		})

		quick := assert.Must(client.New(front.URL, &client.Options{Patience: time.Second}))(t)
		_, err := quick.Send(t.Context(), room.sending(t, filepath.Join(room.files, name)))
		assert.True(t, what, err != nil && strings.Contains(err.Error(), "no answer of a sendroom server"))
		front.Close()
	}
}

func TestSomebodyWithoutAKeySendsToARequest(t *testing.T) {
	t.Parallel()

	room := newPlace(t)
	write(t, filepath.Join(room.files, name), 2*megabyte)

	give, keep, err := room.client.Request(t.Context(), room.key, &client.NewRequest{Title: "Photos", Keep: time.Hour, Bytes: 5 * megabyte, Transfers: 2})
	assert.OK(t, err)

	invited := assert.Must(room.client.Invited(t.Context(), give))(t)
	assert.Equal(t, "title", invited.Title, "Photos")

	wanted := &client.Sending{Files: gather(t, filepath.Join(room.files, name)), Request: give}
	sent := assert.Must(room.client.Send(t.Context(), wanted))(t)
	assert.True(t, "there is no link", sent.Link == nil)

	inbox := assert.Must(room.client.OpenInbox(t.Context(), keep))(t)
	target := t.TempDir()
	assert.OK(t, inbox.Complete[0].Save(t.Context(), target, func(int64, int64) {}))
	same(t, target, room.files)

	foreign := *keep
	foreign.Secret = give.Secret
	_, err = room.client.OpenInbox(t.Context(), &foreign)
	assert.True(t, "the link to send opens nothing", client.Is(err, api.TypeDenied))

	// Rubbish does not stand in the way of the rest.
	rubbish := format.NewID()
	outside := assert.Must(give.Secret.Room(""))(t)
	raw(t, room, http.MethodPut, "requests/"+give.ID+"/transfers/"+rubbish, outside.Access, `{"size":10,"index_size":5,"upload_hash":"`+vault.Hash("x")+`"}`, http.StatusCreated)
	inbox = assert.Must(room.client.OpenInbox(t.Context(), keep))(t)
	assert.Equal(t, "arriving", inbox.Arriving, 1)
	assert.Must(room.vault.Append(rubbish, 0, 10, strings.NewReader("0123456789"), func() {}))(t)
	inbox = assert.Must(room.client.OpenInbox(t.Context(), keep))(t)
	assert.Equal(t, "opened", len(inbox.Complete), 1)
	assert.Is(t, "broken", inbox.Broken[rubbish], format.ErrDamage)

	_, err = room.client.Send(t.Context(), wanted)
	assert.True(t, "it takes two", client.Is(err, api.TypeQuota))

	assert.OK(t, room.client.Delete(t.Context(), room.key, give.ID))
	assert.Equal(t, "all is deleted", len(assert.Must(os.ReadDir(filepath.Join(room.data, "transfers")))(t)), 0)
	assert.Equal(t, "requests", len(assert.Must(room.client.Requests(t.Context(), room.key))(t)), 0)
}

func raw(t *testing.T, room *place, method, path, proof, body string, want int) {
	t.Helper()

	request := assert.Must(http.NewRequestWithContext(t.Context(), method, room.server.URL+api.Prefix+path, strings.NewReader(body)))(t)
	request.Header.Set("Authorization", "Bearer "+proof)

	response, err := http.DefaultClient.Do(request)
	assert.OK(t, err)

	content := assert.Must(io.ReadAll(response.Body))(t)
	assert.OK(t, response.Body.Close())

	if response.StatusCode != want {
		t.Fatalf("%s %s: %d %s", method, path, response.StatusCode, content)
	}
}

func TestLongListsComeInPages(t *testing.T) {
	t.Parallel()

	room := newPlace(t)
	owner := assert.Must(room.vault.Keys.Find(room.key))(t).ID

	for range 250 {
		assert.Must(room.vault.Create(&vault.Transfer{ID: format.NewID(), Owner: owner, Size: 2, Index: 1, Keep: time.Hour}))(t)
	}

	found := assert.Must(room.client.Transfers(t.Context(), room.key))(t)
	slices.SortFunc(found, func(one, other api.Transfer) int { return strings.Compare(one.ID, other.ID) })
	assert.Equal(t, "each once", len(slices.CompactFunc(found, func(one, other api.Transfer) bool { return one.ID == other.ID })), 250)
}

func TestStrangeAnswersAreNoSuccess(t *testing.T) {
	t.Parallel()

	room := newPlace(t)
	write(t, filepath.Join(room.files, name), 10)

	quick := assert.Must(client.New(room.server.URL, &client.Options{Patience: time.Second}))(t)

	for what, answer := range map[string]http.HandlerFunc{
		"a page":    func(writer http.ResponseWriter, _ *http.Request) { assert.Must(io.WriteString(writer, "<html>"))(t) },
		"an empty":  func(writer http.ResponseWriter, _ *http.Request) { assert.Must(io.WriteString(writer, "{}"))(t) },
		"a refusal": func(writer http.ResponseWriter, _ *http.Request) { writer.WriteHeader(http.StatusForbidden) },
		"a gateway": func(writer http.ResponseWriter, _ *http.Request) { writer.WriteHeader(http.StatusBadGateway) },
		"a redirect": func(writer http.ResponseWriter, _ *http.Request) {
			writer.Header().Set("Location", "/x")
			writer.WriteHeader(http.StatusFound)
		},
	} {
		room.answer.Store(&answer)

		_, err := quick.Send(t.Context(), room.sending(t, filepath.Join(room.files, name)))
		assert.True(t, what+" is no success of sending", err != nil)

		_, err = quick.Open(t.Context(), &format.Link{Server: room.server.URL, Kind: format.Transfer, ID: format.NewID()}, "", "")
		assert.True(t, what+" is no success of receiving", err != nil)
	}
}

// A proxy with the settings of nginx takes no more than a megabyte at once.
func TestAProxyThatRefusesLargeBodies(t *testing.T) {
	t.Parallel()

	room := newPlace(t)
	write(t, filepath.Join(room.files, name), 5*megabyte)

	behind := api.New(&api.Options{Vault: room.vault, Longest: 24 * time.Hour, Now: time.Now, Log: slog.New(slog.DiscardHandler)})
	narrow := http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.ContentLength > megabyte {
			writer.WriteHeader(http.StatusRequestEntityTooLarge)

			return
		}

		behind.ServeHTTP(writer, request)
	})
	room.answer.Store(&narrow)

	sent := assert.Must(room.client.Send(t.Context(), room.sending(t, filepath.Join(room.files, name))))(t)
	same(t, room.get(t, sent.Link, ""), room.files)
}

// One that passes on what is complete, and waits a second for that. The line gives it 200 kB in that time.
func TestAProxyThatDoesNotWaitForASlowLine(t *testing.T) {
	t.Parallel()

	const portion = 10 << 10

	room := newPlace(t)
	write(t, filepath.Join(room.files, name), 300<<10)

	behind := api.New(&api.Options{Vault: room.vault, Longest: 24 * time.Hour, Now: time.Now, Log: slog.New(slog.DiscardHandler)})
	impatient := http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodPatch {
			behind.ServeHTTP(writer, request)

			return
		}

		var body bytes.Buffer

		for range 20 {
			if _, err := io.CopyN(&body, request.Body, portion); errors.Is(err, io.EOF) {
				request.Body = io.NopCloser(&body)
				behind.ServeHTTP(writer, request)

				return
			}

			time.Sleep(50 * time.Millisecond)
		}

		panic(http.ErrAbortHandler)
	})
	room.answer.Store(&impatient)

	sent := assert.Must(room.client.Send(t.Context(), room.sending(t, filepath.Join(room.files, name))))(t)
	same(t, room.get(t, sent.Link, ""), room.files)
}

func TestGathersWhatCanBeSent(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	write(t, filepath.Join(root, "d", "x"), 1)
	write(t, filepath.Join(root, "x"), 1)
	assert.OK(t, os.MkdirAll(filepath.Join(root, "d", "empty", "too"), 0o700))

	found := assert.Must(client.Gather([]string{filepath.Join(root, "d")}))(t)
	assert.Equal(t, "names", found.Files[0].Path, "d/x")
	assert.Equal(t, "empty", found.Empty, []string{filepath.Join(found.Files[0].Place, "..", "empty", "too")})

	for what, arguments := range map[string][]string{
		"missing": {filepath.Join(root, "missing")},
		"twice":   {filepath.Join(root, "x"), filepath.Join(root, "d", "x")},
		"nothing": {filepath.Join(root, "d", "empty")},
	} {
		_, err := client.Gather(arguments)
		assert.True(t, what, err != nil)
	}

	if runtime.GOOS == "windows" {
		return
	}

	assert.OK(t, os.Symlink("x", filepath.Join(root, "d", "link")))
	found = assert.Must(client.Gather([]string{filepath.Join(root, "d", "link"), filepath.Join(root, "d")}))(t)
	assert.Equal(t, "a link that was named", found.Files[0].Path, "link")
	assert.Equal(t, "others", found.Others[0].Why, "a symbolic link")

	_, err := client.Gather([]string{os.DevNull})
	assert.True(t, "a device", err != nil)

	write(t, filepath.Join(root, "bad")+"/a\nb", 1)
	_, err = client.Gather([]string{filepath.Join(root, "bad") + "/a\nb"})
	assert.Is(t, "a line break", err, format.ErrName)

	found, err = client.Gather([]string{filepath.Join(root, "bad")})
	assert.True(t, "a line break in a directory", err != nil && len(found.Others) == 1)
}

func TestAddressesOfServers(t *testing.T) {
	t.Parallel()

	for text, want := range map[string]error{
		"https://send.example.org/": nil, "http://localhost:1": nil, "http://[::1]:1": nil,
		"http://send.example.org": client.ErrInsecure, "send.example.org": client.ErrServer, "https://x/y": client.ErrServer,
		"https://a@b": client.ErrServer, "": client.ErrServer, "ftp://x": client.ErrServer, "https://x?y": client.ErrServer,
	} {
		_, err := client.New(text, &client.Options{})
		assert.Is(t, text, err, want)
	}

	assert.Must(client.New("http://send.example.org", &client.Options{Insecure: true}))(t)
}

func TestAKeyThatIsNotKnown(t *testing.T) {
	t.Parallel()

	room := newPlace(t)
	assert.Equal(t, "name", assert.Must(room.client.Account(t.Context(), room.key))(t).Name, "me")

	_, err := room.client.Account(t.Context(), "x")
	assert.True(t, "refused", client.Is(err, api.TypeSignIn))
}

func TestWhatIsRememberedAndDamagedIsForgotten(t *testing.T) {
	t.Parallel()

	room := newPlace(t)
	path := filepath.Join(room.files, name)
	write(t, path, 20*megabyte)

	for _, damaged := range []string{"state.json", "index"} {
		wanted := room.sending(t, path)
		ctx, progress := stopAt(t, megabyte)
		wanted.Progress = progress
		_, err := room.client.Send(ctx, wanted)
		assert.Is(t, "stopped", err, errStop)

		found := assert.Must(filepath.Glob(filepath.Join(room.states, "*", damaged)))(t)
		assert.OK(t, os.Remove(found[0]))
		assert.Must(room.client.Send(t.Context(), room.sending(t, path)))(t)
		assert.Equal(t, "remembered", len(assert.Must(os.ReadDir(room.states))(t)), 0)
	}
}

func TestTheProofOfOneServerIsNotShownToAnother(t *testing.T) {
	t.Parallel()

	var asked atomic.Int64

	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { asked.Add(1) }))
	t.Cleanup(other.Close)

	first := httptest.NewServer(http.RedirectHandler(other.URL, http.StatusTemporaryRedirect))
	t.Cleanup(first.Close)

	_, err := assert.Must(client.New(first.URL, &client.Options{}))(t).Account(t.Context(), "secret")
	assert.True(t, "refused", err != nil && asked.Load() == 0)
	assert.True(t, "no secret in the message", !strings.Contains(err.Error(), "secret"))
}

func TestSaysWhenThisMachineIsTheProblem(t *testing.T) {
	t.Parallel()

	room := newPlace(t)
	path := filepath.Join(room.files, name)
	write(t, path, 10)

	wanted := room.sending(t, path)
	wanted.States = path
	_, err := room.client.Send(t.Context(), wanted)
	assert.True(t, "no place to remember", err != nil && strings.Contains(err.Error(), "state"))

	sent := assert.Must(room.client.Send(t.Context(), room.sending(t, path)))(t)
	received := assert.Must(room.client.Open(t.Context(), sent.Link, "", ""))(t)
	assert.True(t, "no place for files", received.Save(t.Context(), path, func(int64, int64) {}) != nil)
	assert.True(t, "no place for files", received.Save(t.Context(), filepath.Join(path, "x"), func(int64, int64) {}) != nil)
}

func TestADownloadThatWasCutWhileItNamedItsFiles(t *testing.T) {
	t.Parallel()

	room := newPlace(t)
	write(t, filepath.Join(room.files, "d", "x"), 100)
	write(t, filepath.Join(room.files, "d", "y"), 100)

	sent := assert.Must(room.client.Send(t.Context(), room.sending(t, filepath.Join(room.files, "d"))))(t)
	received := assert.Must(room.client.Open(t.Context(), sent.Link, "", ""))(t)
	target := t.TempDir()

	// The first name cannot be given, so everything is there without a name.
	assert.True(t, "it is in the way", received.Save(t.Context(), target, func(int64, int64) {
		assert.OK(t, os.WriteFile(filepath.Join(target, "d"), nil, 0o600))
	}) != nil)
	assert.OK(t, os.Remove(filepath.Join(target, "d")))

	// One has its name already, and another one has both, because giving a name takes two steps.
	parts := assert.Must(filepath.Glob(filepath.Join(target, ".sendroom-*", "part-*")))(t)
	assert.OK(t, os.Mkdir(filepath.Join(target, "d"), 0o700))
	assert.OK(t, os.Rename(parts[0], filepath.Join(target, "d", "x")))
	assert.OK(t, os.Link(parts[1], filepath.Join(target, "d", "y")))
	assert.OK(t, received.Save(t.Context(), target, func(int64, int64) { t.Error("nothing has to come again") }))
	assert.OK(t, os.Chtimes(filepath.Join(target, "d", "x"), time.Time{}, received.Index.Files[0].Modified))
	same(t, target, room.files)
}
