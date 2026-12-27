package client

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"filippo.io/age"
	"golang.org/x/sync/errgroup"
	"golang.org/x/text/unicode/norm"

	"github.com/umpty/sendroom/internal/api"
	"github.com/umpty/sendroom/internal/disk"
	"github.com/umpty/sendroom/internal/format"
	"github.com/umpty/sendroom/internal/vault"
)

const (
	// workPrefix is how the directory begins in which files arrive.
	workPrefix = format.Reserved
	// noteEvery is after how many bytes a download writes down how far it is.
	noteEvery = 64 << 20
	// syncs is how many files are flushed to the disk at once.
	syncs  = 8
	common = 0o666
	room   = 0o777
)

// The reasons not to write a file.
var (
	errExists  = errors.New("is there already, choose another directory with --output")
	errForeign = errors.New("is a name that this system does not allow")
	errAlike   = errors.New("have the same name on this system")
	errNoSpace = errors.New("the disk has no room for this")
)

// Received is a transfer that somebody can download.
type Received struct {
	Transfer api.Transfer
	Index    *format.Index

	client *Client
	proof  string
}

// Ticket returns that of a download into a directory that was stopped, or nothing. With it the download goes on even
// when others have tried too many passwords.
func Ticket(directory, id string) string {
	var one note
	if !format.ValidID(id) || disk.ReadJSON(filepath.Join(directory, workPrefix+id, stateName), &one) != nil {
		return ""
	}

	return one.Ticket
}

// with adds a ticket to a proof.
func with(proof, ticket string) string {
	if ticket == "" {
		return proof
	}

	return proof + "." + ticket
}

// Open reads the list of files behind a link. It does not count as a download. The ticket is that of a download that was
// stopped, or empty.
func (c *Client) Open(ctx context.Context, link *format.Link, password, ticket string) (*Received, error) {
	room, key, err := enter(link, password)
	if err != nil {
		return nil, err
	}

	var transfer api.Transfer
	if problem := c.exchange(ctx, http.MethodGet, "transfers/"+link.ID, with(room.Proof(), ticket), nil, &transfer); problem != nil {
		return nil, problem
	}

	received, err := c.list(ctx, &transfer, with(room.Proof(), ticket), key)
	if err != nil {
		return nil, err
	}

	received.proof = room.Proof()

	return received, nil
}

func (c *Client) list(ctx context.Context, transfer *api.Transfer, proof string, key age.Identity) (*Received, error) {
	if !format.ValidID(transfer.ID) {
		return nil, errAnswer
	}

	sealed, err := c.whole(ctx, "transfers/"+transfer.ID+"/index", proof, transfer.IndexSize)
	if err != nil {
		return nil, err
	}

	index, err := format.OpenIndex(bytes.NewReader(sealed), key)
	if err != nil {
		return nil, err //nolint:wrapcheck // it says what is wrong with the list
	}

	return &Received{Transfer: *transfer, Index: index, client: c, proof: proof}, nil
}

// Inbox is what was sent to a request.
type Inbox struct {
	Complete []*Received
	// Arriving is how many uploads are not complete.
	Arriving int
	// Broken are the ones that cannot be opened, by their name on the server.
	Broken map[string]error
}

// OpenInbox reads the lists of files of everything that was sent to a request.
func (c *Client) OpenInbox(ctx context.Context, link *format.Link) (*Inbox, error) {
	room, key, err := enter(link, "")
	if err != nil {
		return nil, err
	}

	transfers, err := c.pages(ctx, "requests/"+link.ID+"/transfers", room.Access)
	if err != nil {
		return nil, err
	}

	inbox := &Inbox{Broken: map[string]error{}}

	for index := range transfers {
		if !transfers[index].Complete() {
			inbox.Arriving++

			continue
		}

		one, err := c.list(ctx, &transfers[index], room.Access, key)

		switch {
		case errors.Is(err, format.ErrDamage), errors.Is(err, format.ErrNewer), errors.Is(err, format.ErrName), errors.Is(err, format.ErrBig), errors.Is(err, format.ErrMany):
			// Anybody with the link can send rubbish. It does not stand in the way of the rest.
			inbox.Broken[transfers[index].ID] = err
		case err != nil:
			return nil, err
		default:
			inbox.Complete = append(inbox.Complete, one)
		}
	}

	return inbox, nil
}

// note is what a download that was cut needs to go on.
type note struct {
	Ticket string `json:"ticket"`
	// Done is how many bytes of the files are safe on the disk.
	Done int64 `json:"done"`
	// Whole is set when everything arrived and the files get their names.
	Whole bool `json:"whole"`
}

// arrival is a download that is under way.
type arrival struct {
	*Received

	target   *os.Root
	work     string
	note     note
	progress func(done, all int64)
	// fresh are the files that the disk may not have yet.
	fresh []string
}

// Saved tells whether a directory has all files of a transfer, with their sizes, from an earlier download.
func Saved(directory string, one *Received) bool {
	target, err := os.OpenRoot(directory)
	if err != nil {
		return false
	}

	saved := true

	for _, file := range one.Index.Files {
		info, err := target.Lstat(filepath.FromSlash(file.Path))
		if err != nil || !info.Mode().IsRegular() || info.Size() != file.Size || !info.ModTime().Equal(file.Modified) {
			saved = false

			break
		}
	}

	return target.Close() == nil && saved
}

// Tidy removes what is left of a download after all of its files got their names.
func (r *Received) Tidy(directory string) error {
	work := filepath.Join(directory, workPrefix+r.Transfer.ID)

	lock, err := disk.Lock(filepath.Join(work, lockName), false)
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, disk.ErrLocked) {
		// Nothing is left, or another program is at it.
		return nil
	}

	if err == nil {
		err = errors.Join(lock.Close(), os.RemoveAll(work))
	}

	if err != nil {
		return fmt.Errorf("the files are complete, but %q stays: %w", work, err)
	}

	return nil
}

// Begun tells whether a directory has a part of a transfer that Save goes on with.
func (r *Received) Begun(directory string) bool {
	info, err := os.Lstat(filepath.Join(directory, workPrefix+r.Transfer.ID))

	return err == nil && info.IsDir()
}

// Save writes the files into a directory. None of them has its name before all of them are complete.
func (r *Received) Save(ctx context.Context, directory string, progress func(done, all int64)) error {
	made := missing(directory)

	if err := os.MkdirAll(directory, room); err != nil { //nolint:gosec // the umask of the user decides, as for every program
		return plain(directory, err)
	}

	target, err := os.OpenRoot(directory)
	if err != nil {
		return plain(directory, err)
	}

	one := &arrival{Received: r, target: target, work: workPrefix + r.Transfer.ID, progress: progress}
	err = errors.Join(one.save(ctx, directory), target.Close())
	if err != nil {
		for _, empty := range made {
			// One that holds what the next run needs refuses to go.
			if os.Remove(empty) != nil {
				break
			}
		}
	}

	return err
}

// missing lists a directory and those above it that are not there yet, the innermost first.
func missing(directory string) []string {
	var found []string

	for at := filepath.Clean(directory); ; at = filepath.Dir(at) {
		if _, err := os.Lstat(at); !errors.Is(err, os.ErrNotExist) {
			return found
		}

		found = append(found, at)
	}
}

func (a *arrival) save(ctx context.Context, directory string) error {
	if err := a.target.Mkdir(a.work, disk.PrivateRoom); err != nil && !errors.Is(err, os.ErrExist) {
		return plain(directory, err)
	}

	lock, err := disk.Lock(filepath.Join(directory, a.work, lockName), false)
	if err != nil {
		return fmt.Errorf("%q: %w", directory, err)
	}

	notes := filepath.Join(directory, a.work, stateName)

	err = a.arrive(ctx, directory, notes)
	if err = errors.Join(err, lock.Close()); err != nil {
		if a.note.Ticket == "" || hopeless(err) {
			// There is nothing to go on with.
			err = errors.Join(err, a.target.RemoveAll(a.work))
		}

		return err
	}

	if err := a.target.RemoveAll(a.work); err != nil {
		return fmt.Errorf("the files are complete, but %q stays: %w", a.work, err)
	}

	// The server may forget it now. When it does not hear this, it does so later by itself.
	ctx, cancel := context.WithTimeout(ctx, answerTime)
	defer cancel()

	if a.client.exchange(ctx, http.MethodDelete, a.ticketPath(), a.note.Ticket, nil, nil) != nil {
		return nil
	}

	return nil
}

// hopeless tells whether the same command would fail again.
func hopeless(err error) bool {
	return Is(err, api.TypeGone) || Is(err, api.TypeUsed) || Is(err, api.TypeDenied) || Is(err, api.TypeTyped) || errors.Is(err, format.ErrDamage)
}

func (a *arrival) ticketPath() string {
	return "transfers/" + a.Transfer.ID + "/downloads/" + vault.Hash(a.note.Ticket)
}

func (a *arrival) arrive(ctx context.Context, directory, notes string) error {
	if err := disk.ReadJSON(notes, &a.note); err != nil && !errors.Is(err, os.ErrNotExist) {
		// Without the notes it starts again.
		a.note = note{}
	}

	if !a.note.Whole {
		if err := a.check(directory); err != nil {
			return err
		}

		if err := a.fetch(ctx, notes); err != nil {
			return err
		}
	}

	return a.name()
}

// check finds everything that would go wrong at the end before the download begins.
func (a *arrival) check(directory string) error {
	var problems []error

	alike := map[string]string{}
	parents := map[string]bool{}

	for _, file := range a.Index.Files {
		if err := a.checkName(file.Path); err != nil {
			problems = append(problems, err)
		}

		if other, found := alike[fold(file.Path)]; found {
			problems = append(problems, fmt.Errorf("%q and %q %w", other, file.Path, errAlike))
		}

		alike[fold(file.Path)] = file.Path

		for parent := path.Dir(file.Path); parent != "."; parent = path.Dir(parent) {
			parents[fold(parent)] = true
		}
	}

	for folded, name := range alike {
		if parents[folded] {
			problems = append(problems, fmt.Errorf("%q is a file and a directory: %w", name, format.ErrName))
		}
	}

	if err := errors.Join(problems...); err != nil {
		return err
	}

	available, err := disk.Free(directory)
	if err != nil {
		return plain(directory, err)
	}

	if available < a.Index.Total()-a.note.Done {
		return errNoSpace
	}

	return nil
}

// fold gives names the same text when the system may take them for the same file.
func fold(name string) string {
	if runtime.GOOS == "linux" {
		return name
	}

	return strings.ToLower(norm.NFC.String(name))
}

func (a *arrival) checkName(name string) error {
	if !filepath.IsLocal(filepath.FromSlash(name)) || runtime.GOOS == "windows" && foreign(name) {
		return fmt.Errorf("%q %w", name, errForeign)
	}

	// A directory may be there. The files in it may not.
	if _, err := a.target.Lstat(filepath.FromSlash(name)); !errors.Is(err, os.ErrNotExist) {
		if err != nil {
			return plain(name, err)
		}

		return fmt.Errorf("%q %w", name, errExists)
	}

	return nil
}

func foreign(name string) bool {
	for part := range strings.SplitSeq(name, "/") {
		if strings.ContainsAny(part, `<>:"|?*`) || strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") {
			return true
		}
	}

	return false
}

// fetch gets everything that is not on the disk yet.
func (a *arrival) fetch(ctx context.Context, notes string) error {
	if a.note.Ticket == "" {
		a.note = note{Ticket: format.NewID()}
	}

	// It is written down before the server counts it, so that nobody pays twice.
	if err := disk.WriteJSON(notes, &a.note); err != nil {
		return fmt.Errorf("state: %w", err)
	}

	proof := a.proof
	if a.Transfer.Request == "" {
		proof = with(proof, a.note.Ticket)
	}

	if err := a.client.exchange(ctx, http.MethodPut, a.ticketPath(), proof, nil, nil); err != nil {
		return err
	}

	plain, err := a.content(ctx)
	if err != nil {
		return err
	}

	if err := a.write(ctx, plain, notes); err != nil {
		return err
	}

	a.note.Whole = true
	if err := disk.WriteJSON(notes, &a.note); err != nil {
		return fmt.Errorf("state: %w", err)
	}

	return nil
}

// content opens the sealed bytes. Opening one looks at its last chunk first, so a wrong length is noticed at once.
func (a *arrival) content(ctx context.Context) (io.ReaderAt, error) {
	identity, err := a.Index.Key()
	if err != nil {
		return nil, err //nolint:wrapcheck // it has nothing to add
	}

	from := &remote{
		ctx: ctx, client: a.client, path: "transfers/" + a.Transfer.ID + "/content", proof: a.note.Ticket, size: a.Transfer.Size - a.Transfer.IndexSize,
	}

	plain, size, err := age.DecryptReaderAt(from, from.size, identity)
	if err != nil {
		return nil, unsealed(ctx, err)
	}

	if size != format.Padded(a.Index.Total()) {
		return nil, format.ErrDamage
	}

	return plain, nil
}

// unsealed tells a broken connection from bytes that are not what was sent.
func unsealed(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return context.Cause(ctx) //nolint:wrapcheck // the reason why somebody stopped it
	}

	_, answer := errors.AsType[*api.Problem](err)
	_, foreign := errors.AsType[*answerError](err)

	if answer || foreign || errors.Is(err, ErrStalled) || errors.Is(err, errAnswer) {
		return err
	}

	return fmt.Errorf("%w: %w", format.ErrDamage, err)
}

// write puts the bytes into files that have no name of their own yet.
func (a *arrival) write(ctx context.Context, plain io.ReaderAt, notes string) error {
	start := int64(0)

	for number, file := range a.Index.Files {
		end := start + file.Size

		if file.Size == 0 || end > a.note.Done {
			if err := a.writeOne(ctx, plain, notes, a.part(number), start, end); err != nil {
				return err
			}
		}

		start = end
	}

	return a.remember(notes, start)
}

func (a *arrival) part(number int) string {
	return filepath.Join(a.work, fmt.Sprintf("part-%d", number))
}

func (a *arrival) writeOne(ctx context.Context, plain io.ReaderAt, notes, name string, start, end int64) error {
	file, err := a.target.OpenFile(name, os.O_WRONLY|os.O_CREATE, common)
	if err != nil {
		return fmt.Errorf("write: %w", err)
	}

	a.fresh = append(a.fresh, name)

	err = a.copy(ctx, plain, file, notes, name, start, end)
	if disk.Full(err) {
		err = errNoSpace
	}

	return errors.Join(err, file.Close())
}

func (a *arrival) copy(ctx context.Context, plain io.ReaderAt, file *os.File, notes, name string, start, end int64) error {
	from := min(max(a.note.Done, start), end)
	block := make([]byte, format.ChunkSize)

	// What came after the last note may be zeros after a power cut.
	if err := file.Truncate(from - start); err != nil {
		return fmt.Errorf("write: %w", err)
	}

	for from < end {
		// Reading at the borders of the chunks opens each of them once.
		length := min(format.ChunkSize-from%format.ChunkSize, end-from)

		if _, err := plain.ReadAt(block[:length], from); err != nil && !errors.Is(err, io.EOF) {
			return unsealed(ctx, err)
		}

		if _, err := file.WriteAt(block[:length], from-start); err != nil {
			return fmt.Errorf("write: %w", err)
		}

		from += length
		a.progress(from, a.Index.Total())

		if from-a.note.Done >= noteEvery {
			if err := a.remember(notes, from); err != nil {
				return err
			}

			a.fresh = append(a.fresh, name)
		}
	}

	return nil
}

// remember writes down how far the download is, after the disk has all of it.
func (a *arrival) remember(notes string, done int64) error {
	var work errgroup.Group

	work.SetLimit(syncs)

	for _, name := range a.fresh {
		work.Go(func() error {
			file, err := a.target.OpenFile(name, os.O_WRONLY, common)
			if err != nil {
				return fmt.Errorf("write: %w", err)
			}

			if err := errors.Join(file.Sync(), file.Close()); err != nil {
				return fmt.Errorf("write: %w", err)
			}

			return nil
		})
	}

	if err := work.Wait(); err != nil {
		return err //nolint:wrapcheck // it is wrapped above
	}

	a.fresh, a.note.Done = nil, done

	if err := disk.WriteJSON(notes, &a.note); err != nil {
		return fmt.Errorf("state: %w", err)
	}

	return nil
}

// name gives the files their names. A run that was cut here goes on with those that are left.
func (a *arrival) name() error {
	for number, file := range a.Index.Files {
		from, to := a.part(number), filepath.FromSlash(file.Path)

		if _, err := a.target.Lstat(from); errors.Is(err, os.ErrNotExist) {
			if _, err := a.target.Lstat(to); err == nil {
				continue
			}

			return fmt.Errorf("%q: %w", file.Path, os.ErrNotExist)
		}

		if err := a.target.MkdirAll(filepath.Dir(to), room); err != nil {
			return plain(file.Path, err)
		}

		if !file.Modified.IsZero() {
			if err := a.target.Chtimes(from, time.Time{}, file.Modified); err != nil {
				return plain(file.Path, err)
			}
		}

		if err := a.move(from, to, file.Path); err != nil {
			return err
		}
	}

	return nil
}

// move never writes over a file that came in the meantime. Not every file system can do that in one step.
func (a *arrival) move(from, to, name string) error {
	err := a.target.Link(from, to)
	if err == nil {
		return a.target.Remove(from) //nolint:wrapcheck // the name is in the error
	}

	if a.same(from, to) {
		// An earlier run was cut between the two steps.
		return a.target.Remove(from) //nolint:wrapcheck // the name is in the error
	}

	if errors.Is(err, os.ErrExist) {
		return fmt.Errorf("%q %w", name, errExists)
	}

	if _, err := a.target.Lstat(to); !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("%q %w", name, errExists)
	}

	if err := a.target.Rename(from, to); err != nil {
		return plain(name, err)
	}

	return nil
}

func (a *arrival) same(one, other string) bool {
	first, err := a.target.Lstat(one)
	if err != nil {
		return false
	}

	second, err := a.target.Lstat(other)

	return err == nil && os.SameFile(first, second)
}
