package vault_test

import (
	"bytes"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/iotest"
	"time"

	"github.com/umpty/sendroom/internal/assert"
	"github.com/umpty/sendroom/internal/disk"
	"github.com/umpty/sendroom/internal/vault"
)

const (
	access  = "link.access"
	upload  = "upload"
	one     = "abcdefghijklmnopqrstuvwxya"
	other   = "bbcdefghijklmnopqrstuvwxya"
	guest   = "cbcdefghijklmnopqrstuvwxya"
	index   = "index"
	text    = "0123456789"
	windows = "windows"
)

// clock is the time on the wall of a test.
type clock struct {
	mutex sync.Mutex
	at    time.Time
}

func (c *clock) now() time.Time {
	c.mutex.Lock()
	defer c.mutex.Unlock()

	return c.at
}

func (c *clock) pass(some time.Duration) {
	c.mutex.Lock()
	defer c.mutex.Unlock()

	c.at = c.at.Add(some)
}

type fixture struct {
	*vault.Vault

	clock   *clock
	options vault.Options
}

func open(t *testing.T, change func(*vault.Options)) *fixture {
	t.Helper()

	clock := &clock{at: time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)}
	made := &fixture{clock: clock, options: vault.Options{Directory: t.TempDir(), Now: clock.now, Log: slog.New(slog.DiscardHandler)}}

	if change != nil {
		change(&made.options)
	}

	made.Vault = assert.Must(vault.Open(&made.options))(t)
	t.Cleanup(func() { assert.OK(t, made.Close()) })

	return made
}

// again opens the same directory, as after a restart.
func (f *fixture) again(t *testing.T) {
	t.Helper()
	assert.OK(t, f.Close())
	f.Vault = assert.Must(vault.Open(&f.options))(t)
}

func (f *fixture) files(t *testing.T, id string) []string {
	t.Helper()

	entries, err := os.ReadDir(filepath.Join(f.options.Directory, "transfers", id))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}

	assert.OK(t, err)

	names := []string{}
	for _, entry := range entries {
		names = append(names, entry.Name())
	}

	return names
}

func wanted(id string) *vault.Transfer {
	return &vault.Transfer{
		ID: id, Owner: "me", Link: vault.Hash("link"), Access: vault.Hash("access"), Upload: vault.Hash(upload), Index: int64(len(index)), Size: int64(len(index + text)), Keep: time.Hour,
	}
}

// send makes a transfer that is complete.
func (f *fixture) send(t *testing.T, transfer *vault.Transfer) {
	t.Helper()
	assert.Must(f.Create(transfer))(t)

	state := assert.Must(f.append(transfer.ID, 0, index+text))(t)
	assert.True(t, "complete", state.Complete())
}

func (f *fixture) append(id string, offset int64, content string) (vault.Transfer, error) {
	return f.Append(id, offset, int64(len(content)), strings.NewReader(content), func() {}) //nolint:wrapcheck // it is compared
}

func all(t *testing.T, content *vault.Content, err error) string {
	t.Helper()
	assert.OK(t, err)

	read := assert.Must(io.ReadAll(content))(t)
	assert.OK(t, content.Close())

	return string(read)
}

func TestKeepsWhatWasSentUntilItExpires(t *testing.T) {
	t.Parallel()

	room := open(t, nil)
	created := assert.Must(room.Create(wanted(one)))(t)
	assert.Equal(t, "until the next byte", created.End(), room.clock.now().Add(vault.IdleUpload))

	_, err := room.ForReading(one, access)
	assert.Is(t, "not complete", err, vault.ErrPartial)

	state := assert.Must(room.append(one, 0, "ind"))(t)
	assert.Equal(t, "received", state.Received, 3)
	room.again(t)

	_, err = room.append(one, 0, "ind")
	assert.Is(t, "the same part again", err, vault.ErrOffset)
	_, err = room.append(one, 3, "ex"+text+"x")
	assert.Is(t, "too much", err, vault.ErrLong)

	room.clock.pass(20 * time.Hour)

	state = assert.Must(room.append(one, 3, "ex"+text))(t)
	assert.Equal(t, "expires", state.End(), room.clock.now().Add(time.Hour))
	room.again(t)

	content, err := room.List(one, access)
	assert.Equal(t, "list", all(t, content, err), index)

	_, err = room.Content(one, "ticket")
	assert.Is(t, "content without a download", err, vault.ErrDenied)

	assert.Equal(t, "used", assert.Must(room.Start(one, access, vault.Hash("ticket")))(t).Used, 1)

	content, err = room.Content(one, "ticket")
	assert.Equal(t, "content", all(t, content, err), text)

	room.clock.pass(59*time.Minute + 59*time.Second)
	assert.Must(room.ForReading(one, access))(t)
	room.clock.pass(time.Second)

	// Nobody gets it from this moment on, also before it is swept away.
	_, err = room.ForReading(one, access)
	assert.Is(t, "expired", err, vault.ErrGone)
	_, err = room.Content(one, "ticket")
	assert.Is(t, "expired", err, vault.ErrGone)
	assert.Equal(t, "still there", len(room.files(t, one)), 2)

	room.Sweep()
	assert.Equal(t, "gone from the disk", room.files(t, one), nil)
	assert.Is(t, "deleted twice", room.Remove(one), vault.ErrGone)
}

func TestAnUploadThatStopsIsForgotten(t *testing.T) {
	t.Parallel()

	room := open(t, nil)
	assert.Must(room.Create(wanted(one)))(t)
	room.clock.pass(20 * time.Hour)
	assert.Must(room.append(one, 0, "i"))(t)
	room.clock.pass(23 * time.Hour)
	room.Sweep()
	assert.Must(room.ForUpload(one, upload))(t)
	room.clock.pass(time.Hour)
	room.Sweep()

	_, err := room.ForUpload(one, upload)
	assert.Is(t, "forgotten", err, vault.ErrGone)
	assert.Equal(t, "files", room.files(t, one), nil)
}

func TestProofsOpenNothingElse(t *testing.T) {
	t.Parallel()

	room := open(t, nil)
	room.send(t, wanted(one))

	for _, proof := range []string{"", upload, "x", vault.Hash(access)} {
		_, err := room.ForReading(one, proof)
		assert.Is(t, "read with "+proof, err, vault.ErrDenied)
		_, err = room.Start(one, proof, vault.Hash("x"))
		assert.Is(t, "start with "+proof, err, vault.ErrDenied)
		_, err = room.List(one, proof)
		assert.Is(t, "list with "+proof, err, vault.ErrDenied)
	}

	_, err := room.ForUpload(one, access)
	assert.Is(t, "upload", err, vault.ErrDenied)
	assert.Is(t, "finish", room.Finish(one, "x"), vault.ErrDenied)

	_, err = room.ForReading(other, access)
	assert.Is(t, "another one", err, vault.ErrGone)
}

func TestTheSameCallMakesOneTransfer(t *testing.T) {
	t.Parallel()

	room := open(t, nil)
	assert.Must(room.Create(wanted(one)))(t)
	assert.Must(room.append(one, 0, "i"))(t)
	assert.Equal(t, "again", assert.Must(room.Create(wanted(one)))(t).Received, 1)

	foreign := wanted(one)
	foreign.Upload = vault.Hash("x")

	_, err := room.Create(foreign)
	assert.Is(t, "somebody else", err, vault.ErrTaken)
}

func TestDownloadsAreCounted(t *testing.T) {
	t.Parallel()

	room := open(t, nil)
	limited := wanted(one)
	limited.Limit = 2
	limited.Keep = 24 * time.Hour
	room.send(t, limited)

	assert.Must(room.Start(one, access, vault.Hash("a")))(t)
	assert.Equal(t, "asked twice", assert.Must(room.Start(one, access, vault.Hash("a")))(t).Used, 1)
	assert.Must(room.Start(one, access, vault.Hash("b")))(t)

	_, err := room.Start(one, access, vault.Hash("c"))
	assert.Is(t, "a third one", err, vault.ErrUsed)
	room.again(t)

	_, err = room.Start(one, access, vault.Hash("c"))
	assert.Is(t, "a third one after a restart", err, vault.ErrUsed)
	assert.Equal(t, "still under way", assert.Must(room.Start(one, access, vault.Hash("a")))(t).Used, 2)
	assert.OK(t, room.Finish(one, "a"))

	content, err := room.Content(one, "b")
	assert.Equal(t, "the other one goes on", all(t, content, err), text)
	assert.OK(t, room.Finish(one, "b"))
	assert.Equal(t, "deleted after the last one", room.files(t, one), nil)
}

func TestADownloadThatStandsStillEnds(t *testing.T) {
	t.Parallel()

	room := open(t, nil)
	limited := wanted(one)
	limited.Limit = 1
	limited.Keep = 24 * time.Hour
	room.send(t, limited)
	assert.Must(room.Start(one, access, vault.Hash("a")))(t)

	room.clock.pass(59 * time.Minute)

	reading := assert.Must(room.Content(one, "a"))(t)

	room.clock.pass(5 * time.Hour)
	room.Sweep()
	assert.Equal(t, "it is read", string(assert.Must(io.ReadAll(reading))(t)), text)
	assert.OK(t, reading.Close())

	room.clock.pass(59 * time.Minute)
	assert.OK(t, assert.Must(room.Content(one, "a"))(t).Close())
	room.clock.pass(vault.IdleDownload)
	room.Sweep()
	assert.Equal(t, "deleted", room.files(t, one), nil)
}

func TestDeletingEndsWhatIsUnderWay(t *testing.T) {
	t.Parallel()

	room := open(t, nil)
	room.send(t, wanted(one))
	assert.Must(room.Start(one, access, vault.Hash("a")))(t)

	reading := assert.Must(room.Content(one, "a"))(t)
	_, err := io.ReadFull(reading, make([]byte, 3))
	assert.OK(t, err)

	assert.Must(room.Create(wanted(other)))(t)

	body, sender := io.Pipe()
	ended := make(chan error, 1)

	go func() {
		_, problem := room.Append(other, 0, 10, body, func() { ended <- body.CloseWithError(io.ErrClosedPipe) })
		ended <- problem
	}()

	_, err = sender.Write([]byte("abc"))
	assert.OK(t, err)

	if runtime.GOOS != windows {
		assert.OK(t, room.Remove(one))
	}

	assert.OK(t, room.Remove(other))
	assert.OK(t, <-ended)
	assert.True(t, "the upload failed", <-ended != nil)

	if runtime.GOOS != windows {
		_, err = io.ReadAll(reading)
		assert.Is(t, "the download", err, vault.ErrGone)
	}

	assert.OK(t, reading.Close())
	assert.Equal(t, "files", room.files(t, other), nil)
}

func TestTheNewerConnectionOfAnUploadWins(t *testing.T) {
	t.Parallel()

	room := open(t, nil)
	assert.Must(room.Create(wanted(one)))(t)

	body, sender := io.Pipe()
	ended := make(chan vault.Transfer, 1)

	go func() {
		state, problem := room.Append(one, 0, 10, body, func() { assert.OK(t, body.CloseWithError(io.ErrClosedPipe)) })
		if errors.Is(problem, vault.ErrBroken) {
			ended <- state
		}
	}()

	_, err := sender.Write([]byte("ind"))
	assert.OK(t, err)

	for {
		state, problem := room.append(one, 3, "ex"+text)
		if problem == nil {
			assert.True(t, "complete", state.Complete())

			break
		}

		assert.Is(t, "not yet", problem, vault.ErrOffset)
	}

	assert.Equal(t, "what came before the end stays", (<-ended).Received, 3)
}

func TestABrokenConnectionLosesNothing(t *testing.T) {
	t.Parallel()

	room := open(t, nil)
	assert.Must(room.Create(wanted(one)))(t)

	body := io.MultiReader(strings.NewReader("inde"), iotest.ErrReader(io.ErrUnexpectedEOF))
	state, err := room.Append(one, 0, 15, body, func() {})
	assert.Is(t, "error", err, vault.ErrBroken)
	assert.Equal(t, "received", state.Received, 4)

	state, err = room.Append(one, 4, 11, strings.NewReader("x"), func() {})
	assert.Is(t, "short", err, vault.ErrBroken)
	assert.Equal(t, "received", state.Received, 5)
}

func TestRoomIsTakenBeforeTheFirstByte(t *testing.T) {
	t.Parallel()

	room := open(t, func(options *vault.Options) { options.MaxStorage = 40 })
	room.send(t, wanted(one))
	assert.Must(room.Create(wanted(other)))(t)
	assert.Equal(t, "usage", assert.Must(room.Usage())(t), vault.Usage{Used: 30, Left: 10})

	_, err := room.Create(wanted(guest))
	assert.Is(t, "a third one", err, vault.ErrFull)
	assert.OK(t, room.Remove(other))
	assert.Must(room.Create(wanted(guest)))(t)

	narrow := open(t, func(options *vault.Options) { options.MinFree = 1 << 60 })
	_, err = narrow.Create(wanted(one))
	assert.Is(t, "a full disk", err, vault.ErrFull)

	available := assert.Must(disk.Free(t.TempDir()))(t)
	large := wanted(one)
	large.Size = available * 2 / 3

	wide := open(t, nil)
	assert.Must(wide.Create(large))(t)

	large.ID = other
	_, err = wide.Create(large)
	assert.Is(t, "what is still to come counts", err, vault.ErrFull)
}

func TestOneKeyLeavesRoomForOthers(t *testing.T) {
	t.Parallel()

	room := open(t, func(options *vault.Options) { options.MaxStorage, options.KeyShare = 200, 50 })
	assert.Must(room.Keys.Add("first"))(t)

	large := wanted(one)
	large.Size = 150
	assert.Must(room.Create(large))(t)
	assert.OK(t, room.Remove(one))
	assert.Must(room.Keys.Add("second"))(t)

	_, err := room.Create(large)
	assert.Is(t, "more than its half", err, vault.ErrShare)

	large.Size = 90
	assert.Must(room.Create(large))(t)
	assert.Equal(t, "room", assert.Must(room.Allowance("me"))(t), 10)
	assert.Equal(t, "room of others", assert.Must(room.Allowance("other"))(t), 100)

	more := wanted(other)
	_, err = room.Create(more)
	assert.Is(t, "all together count", err, vault.ErrShare)

	more.Owner = "other"
	assert.Must(room.Create(more))(t)
}

func request() *vault.Request {
	return &vault.Request{ID: one, Owner: "me", Send: vault.Hash("send"), Inbox: vault.Hash("inbox"), Card: []byte("card"), Keep: time.Hour, Bytes: 40, Transfers: 3}
}

func requested(id string) *vault.Transfer {
	transfer := wanted(id)
	transfer.Link, transfer.Access, transfer.Request = "", "", one

	return transfer
}

func TestRequestsTakeWhatTheirOwnerAllows(t *testing.T) {
	t.Parallel()

	room := open(t, nil)
	made := assert.Must(room.CreateRequest(request()))(t)
	assert.Equal(t, "again", assert.Must(room.CreateRequest(request()))(t), made)

	foreign := request()
	foreign.Send = "x"
	_, err := room.CreateRequest(foreign)
	assert.Is(t, "somebody else", err, vault.ErrTaken)

	room.send(t, requested(other))
	room.again(t)

	_, left, err := room.ForSending(one, "send")
	assert.OK(t, err)
	assert.Equal(t, "room", left, vault.Room{Bytes: 25, Transfers: 2})

	_, _, err = room.ForSending(one, "inbox")
	assert.Is(t, "with the wrong link", err, vault.ErrDenied)
	_, _, err = room.ForInbox(one, "send")
	assert.Is(t, "with the wrong link", err, vault.ErrDenied)
	_, err = room.ForReading(other, "send")
	assert.Is(t, "the sender reads nothing", err, vault.ErrDenied)
	_, err = room.ForReading(other, "")
	assert.Is(t, "without a proof", err, vault.ErrDenied)

	assert.Must(room.Create(requested(guest)))(t)
	_, err = room.Create(requested(guest[1:] + "a"))
	assert.Is(t, "more bytes", err, vault.ErrQuota)

	_, inside, err := room.ForInbox(one, "inbox")
	assert.OK(t, err)
	assert.Equal(t, "in the inbox", len(inside), 2)
	assert.Must(room.ForReading(other, "inbox"))(t)

	transfers, requests := room.Owned("me")
	assert.Equal(t, "owned", []int{len(transfers), len(requests)}, []int{2, 1})

	transfers, requests = room.Owned("x")
	assert.Equal(t, "owned by somebody else", []int{len(transfers), len(requests)}, []int{0, 0})

	assert.OK(t, room.RemoveRequest(one))
	assert.Is(t, "deleted twice", room.RemoveRequest(one), vault.ErrGone)
	assert.Equal(t, "files", append(room.files(t, other), room.files(t, guest)...), nil)
	assert.Equal(t, "requests", len(assert.Must(os.ReadDir(filepath.Join(room.options.Directory, "requests")))(t)), 0)
}

func TestARequestClosesAndItsFilesStay(t *testing.T) {
	t.Parallel()

	room := open(t, nil)
	assert.Must(room.CreateRequest(request()))(t)
	assert.Must(room.Create(requested(other)))(t)
	room.clock.pass(time.Hour)

	_, _, err := room.ForSending(one, "send")
	assert.Is(t, "closed", err, vault.ErrClosed)
	_, err = room.Create(requested(guest))
	assert.Is(t, "closed", err, vault.ErrClosed)

	assert.Must(room.append(other, 0, index+text))(t)
	room.Sweep()

	_, inside, err := room.ForInbox(one, "inbox")
	assert.OK(t, err)
	assert.Equal(t, "what was on its way arrived", inside[0].Complete(), true)

	room.clock.pass(time.Hour)
	room.Sweep()

	_, _, err = room.ForInbox(one, "inbox")
	assert.Is(t, "over", err, vault.ErrGone)
	assert.Equal(t, "requests", len(assert.Must(os.ReadDir(filepath.Join(room.options.Directory, "requests")))(t)), 0)
}

func TestLeftoversAreCleanedUp(t *testing.T) {
	t.Parallel()

	room := open(t, nil)
	room.send(t, wanted(one))

	// A server that was killed while it deleted something.
	assert.OK(t, os.Remove(filepath.Join(room.options.Directory, "transfers", one, "state.json")))
	assert.OK(t, os.WriteFile(filepath.Join(room.options.Directory, "requests", ".new-1"), []byte("x"), 0o600))
	room.again(t)
	assert.Equal(t, "files", room.files(t, one), nil)
	assert.Equal(t, "requests", len(assert.Must(os.ReadDir(filepath.Join(room.options.Directory, "requests")))(t)), 0)
}

func TestWhatOthersPutThereIsLeftAlone(t *testing.T) {
	t.Parallel()

	room := open(t, nil)
	room.send(t, wanted(one))

	strange := []string{filepath.Join("transfers", ".DS_Store"), filepath.Join("transfers", other), filepath.Join("requests", ".DS_Store"), filepath.Join("requests", "x.json")}
	for _, path := range strange {
		assert.OK(t, os.WriteFile(filepath.Join(room.options.Directory, path), []byte("x"), 0o600))
	}

	assert.OK(t, os.Mkdir(filepath.Join(room.options.Directory, "transfers", "mine"), 0o700))
	room.again(t)
	assert.Must(room.ForReading(one, access))(t)

	for _, path := range append(strange, filepath.Join("transfers", "mine")) {
		assert.Must(os.Stat(filepath.Join(room.options.Directory, path)))(t)
	}
}

func TestDamagedAndNewerDataIsLeftAlone(t *testing.T) {
	t.Parallel()

	for name, path := range map[string]string{
		"state":    filepath.Join("transfers", one, "state.json"),
		"request":  filepath.Join("requests", one+".json"),
		"keys":     "keys.json",
		"sessions": "sessions.json",
		"format":   "format",
	} {
		room := open(t, nil)
		room.send(t, wanted(one))
		assert.Must(room.CreateRequest(request()))(t)
		assert.Must(room.Keys.Add("me"))(t)
		assert.OK(t, room.Sessions.Begin("x", "me"))
		assert.OK(t, room.Close())
		assert.OK(t, os.WriteFile(filepath.Join(room.options.Directory, path), []byte("2"), 0o600))

		_, err := vault.Open(&room.options)
		assert.True(t, name+" is refused", err != nil)
		assert.Equal(t, name, string(assert.Must(os.ReadFile(filepath.Join(room.options.Directory, path)))(t)), "2") //nolint:gosec // it is in a directory of the test
		assert.OK(t, os.RemoveAll(filepath.Join(room.options.Directory, path)))
		room.Vault = assert.Must(vault.Open(&room.options))(t)
	}
}

func TestOneServerPerDirectory(t *testing.T) {
	t.Parallel()

	room := open(t, nil)
	_, err := vault.Open(&room.options)
	assert.Is(t, "second", err, disk.ErrLocked)
}

func TestKeysComeAndGoWhileTheServerRuns(t *testing.T) {
	t.Parallel()

	room := open(t, nil)
	outside := assert.Must(vault.OpenKeys(room.options.Directory, time.Now))(t)

	key := assert.Must(outside.Add("anna"))(t)
	assert.True(t, "it is recognized", strings.HasPrefix(key, vault.KeyPrefix))

	found := assert.Must(room.Keys.Find(key))(t)
	assert.Equal(t, "name", found.Name, "anna")
	assert.Equal(t, "by its name in the data", assert.Must(room.Keys.ByID(found.ID))(t), found)

	_, err := outside.Add("anna")
	assert.Is(t, "twice", err, vault.ErrKeyTaken)

	for _, name := range []string{"", "a b", "a\nb", strings.Repeat("x", 41)} {
		_, err = outside.Add(name)
		assert.Is(t, name, err, vault.ErrKeyName)
	}

	for _, text := range []string{"", key[1:], strings.ToUpper(key)} {
		_, err = room.Keys.Find(text)
		assert.Is(t, text, err, vault.ErrDenied)
	}

	content := assert.Must(os.ReadFile(filepath.Join(room.options.Directory, "keys.json")))(t)
	assert.True(t, "the key is not stored", !bytes.Contains(content, []byte(key[len(vault.KeyPrefix):])))

	assert.OK(t, outside.Remove("anna"))
	assert.Is(t, "removed twice", outside.Remove("anna"), vault.ErrKeyGone)
	_, err = room.Keys.Find(key)
	assert.Is(t, "removed", err, vault.ErrDenied)
}

func TestManyKeysAtOnce(t *testing.T) {
	t.Parallel()

	directory := t.TempDir()

	var work sync.WaitGroup

	for number := range 20 {
		work.Go(func() {
			keys, err := vault.OpenKeys(directory, time.Now)
			if err == nil {
				_, err = keys.Add(strings.Repeat("x", number+1))
			}

			if err != nil {
				t.Error(err)
			}
		})
	}

	work.Wait()
	assert.Equal(t, "keys", len(assert.Must(assert.Must(vault.OpenKeys(directory, time.Now))(t).List())(t)), 20)
}

func TestSessionsEnd(t *testing.T) {
	t.Parallel()

	room := open(t, nil)
	assert.OK(t, room.Sessions.Begin("a", "me"))
	assert.OK(t, room.Sessions.Begin("b", "me"))
	room.again(t)
	assert.Equal(t, "key", assert.Must(room.Sessions.Find("a"))(t), "me")
	assert.OK(t, room.Sessions.End("a"))

	_, err := room.Sessions.Find("a")
	assert.Is(t, "ended", err, vault.ErrDenied)

	for range 8 {
		room.clock.pass(vault.SessionIdle - time.Hour)

		_, err = room.Sessions.Find("b")
		room.Sweep()

		if err != nil {
			break
		}
	}

	assert.Is(t, "too old", err, vault.ErrDenied)

	assert.OK(t, room.Sessions.Begin("c", "me"))
	room.clock.pass(vault.SessionIdle)
	_, err = room.Sessions.Find("c")
	assert.Is(t, "idle", err, vault.ErrDenied)

	room.Sweep()

	content := assert.Must(os.ReadFile(filepath.Join(room.options.Directory, "sessions.json")))(t)
	assert.Equal(t, "nothing is kept", string(content), "{}")
}

// Whoever wants to make room on a full disk has to sign in first.
func TestSessionsDoNotNeedTheDisk(t *testing.T) {
	t.Parallel()

	room := open(t, nil)
	assert.OK(t, room.Sessions.Begin("a", "me"))

	path := filepath.Join(room.options.Directory, "sessions.json")
	assert.OK(t, os.Remove(path))
	assert.OK(t, os.MkdirAll(filepath.Join(path, "x"), 0o700))
	room.clock.pass(2 * time.Hour)
	assert.Equal(t, "an old one", assert.Must(room.Sessions.Find("a"))(t), "me")
	assert.True(t, "it says that it is not written", room.Sessions.Begin("b", "me") != nil)
	assert.Equal(t, "a new one", assert.Must(room.Sessions.Find("b"))(t), "me")
	assert.True(t, "it says that it is not written", room.Sessions.End("a") != nil)

	assert.OK(t, os.RemoveAll(path))
	room.Sweep()
	room.again(t)
	assert.Equal(t, "written later", assert.Must(room.Sessions.Find("b"))(t), "me")

	_, err := room.Sessions.Find("a")
	assert.Is(t, "ended", err, vault.ErrDenied)
}

func TestOnlyTheOwnerCanReadTheData(t *testing.T) {
	t.Parallel()

	if runtime.GOOS == windows {
		t.Skip("Windows has other rights")
	}

	room := open(t, func(options *vault.Options) { options.Directory = filepath.Join(options.Directory, "made") })
	room.send(t, wanted(one))
	assert.Must(room.CreateRequest(request()))(t)
	assert.Must(room.Keys.Add("me"))(t)

	open := []string{}

	assert.OK(t, filepath.WalkDir(room.options.Directory, func(path string, entry os.DirEntry, err error) error {
		assert.OK(t, err)

		if assert.Must(entry.Info())(t).Mode().Perm()&0o077 != 0 {
			open = append(open, path)
		}

		return nil
	}))
	assert.Equal(t, "readable by others", slices.Compact(open), []string{})
}

func TestWhatCannotBeDeletedIsTriedAgain(t *testing.T) {
	t.Parallel()

	if runtime.GOOS == windows || os.Geteuid() == 0 {
		t.Skip("needs a directory that the user cannot write to")
	}

	room := open(t, nil)
	room.send(t, wanted(one))

	directory := filepath.Join(room.options.Directory, "transfers", one)
	assert.OK(t, os.Chmod(directory, 0o500)) //nolint:gosec // it takes rights away
	assert.True(t, "it says so", room.Remove(one) != nil)

	_, err := room.ForReading(one, access)
	assert.Is(t, "out of reach", err, vault.ErrGone)
	assert.OK(t, os.Chmod(directory, 0o700)) //nolint:gosec // it is a directory
	room.Sweep()
	assert.Equal(t, "files", room.files(t, one), nil)
}
