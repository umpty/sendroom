package vault

import (
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/umpty/sendroom/internal/disk"
)

const blockBytes = 256 << 10

// Transfer is the state of a transfer as it is on the disk.
type Transfer struct {
	ID string `json:"id"`
	// Owner is the key that made it, or that made the request it belongs to.
	Owner   string `json:"owner"`
	Request string `json:"request,omitempty"`
	// Link, Access and Upload are the hashes of the proofs that let somebody try a password, read and write.
	Link   string `json:"link,omitempty"`
	Access string `json:"access,omitempty"`
	Upload string `json:"upload"`
	// Size is how many bytes there are, of which the first Index are the sealed list of files.
	Size     int64     `json:"size"`
	Index    int64     `json:"index"`
	Received int64     `json:"received"`
	Created  time.Time `json:"created"`
	// Touched is when the last byte came.
	Touched time.Time `json:"touched"`
	// Keep is how long it stays after it is complete.
	Keep    time.Duration `json:"keep"`
	Expires time.Time     `json:"expires,omitzero"`
	// Limit is how many downloads there can be, or 0 for any number.
	Limit int `json:"limit"`
	Used  int `json:"used"`
	// Downloads are the hashes of those that are under way.
	Downloads []string `json:"downloads,omitempty"`
}

// Complete tells whether all bytes are there.
func (t *Transfer) Complete() bool { return t.Received == t.Size }

// End is when the transfer is deleted at the latest.
func (t *Transfer) End() time.Time {
	if t.Complete() {
		return t.Expires
	}

	return t.Touched.Add(IdleUpload)
}

// holder is a transfer with what is only in memory. The mutex guards all that changes: Received, Touched, Expires, Used
// and Downloads. The rest is the same from the start to the end.
type holder struct {
	Transfer

	mutex sync.Mutex
	// arrived is a copy of Received that can be read without the mutex.
	arrived atomic.Int64
	// gone is closed when the transfer is deleted.
	gone    chan struct{}
	deleted bool
	turn    *turn
	// seen is when each download was active the last time, and reading how many connections it has.
	seen    map[string]time.Time
	reading map[string]int
}

// turn is an upload that is writing now.
type turn struct {
	interrupt func()
	done      chan struct{}
}

func newHolder(transfer *Transfer) *holder {
	one := &holder{Transfer: *transfer, gone: make(chan struct{}), seen: map[string]time.Time{}, reading: map[string]int{}}
	one.arrived.Store(transfer.Received)

	return one
}

func (h *holder) copy() Transfer {
	copied := h.Transfer
	copied.Downloads = slices.Clone(h.Downloads)

	return copied
}

// ended tells whether nobody can use the transfer any more. The caller holds the mutex.
func (h *holder) ended(now time.Time) bool {
	return h.deleted || !now.Before(h.End()) || h.Limit > 0 && h.Used >= h.Limit && !h.underWay(now)
}

func (h *holder) underWay(now time.Time) bool {
	return slices.ContainsFunc(h.Downloads, func(hash string) bool { return h.live(hash, now) })
}

func (h *holder) live(hash string, now time.Time) bool {
	return slices.Contains(h.Downloads, hash) && (h.reading[hash] > 0 || now.Sub(h.seen[hash]) < IdleDownload)
}

func (h *holder) over(now time.Time) bool {
	h.mutex.Lock()
	defer h.mutex.Unlock()

	return h.ended(now)
}

func (v *Vault) save(one *Transfer) error {
	return disk.WriteJSON(v.path(transfersName, one.ID, stateFile), one) //nolint:wrapcheck // it names the file
}

// Create makes room for a transfer before the first byte of it comes. The same call again returns what is there.
func (v *Vault) Create(wanted *Transfer) (Transfer, error) {
	v.mutex.Lock()

	if found, exists := v.transfers[wanted.ID]; exists {
		v.mutex.Unlock()

		return found.repeated(wanted)
	}

	if err := v.fits(wanted); err != nil {
		v.mutex.Unlock()

		return Transfer{}, err
	}

	one := newHolder(wanted)
	one.Created = v.now()
	one.Touched = one.Created
	v.transfers[one.ID] = one

	// Whoever finds it now waits until it is on the disk.
	one.mutex.Lock()
	defer one.mutex.Unlock()
	v.mutex.Unlock()

	err := os.Mkdir(v.path(transfersName, one.ID), disk.PrivateRoom)
	if err == nil {
		err = errors.Join(v.save(&one.Transfer), disk.Sync(v.path(transfersName)))
	}

	if err != nil {
		one.deleted = true
		close(one.gone)
		v.discard(v.path(transfersName, one.ID))
		v.forget(one.ID)

		return Transfer{}, full(fmt.Errorf("transfer: %w", err))
	}

	return one.copy(), nil
}

func (v *Vault) forget(id string) {
	v.mutex.Lock()
	defer v.mutex.Unlock()

	delete(v.transfers, id)
}

func (h *holder) repeated(wanted *Transfer) (Transfer, error) {
	h.mutex.Lock()
	defer h.mutex.Unlock()

	if h.deleted || h.Upload != wanted.Upload || h.Size != wanted.Size || h.Index != wanted.Index {
		return Transfer{}, ErrTaken
	}

	return h.copy(), nil
}

// fits checks the room on the disk, and that of the request. The caller holds the mutex.
func (v *Vault) fits(wanted *Transfer) error {
	if wanted.Request != "" {
		if err := v.takes(wanted); err != nil {
			return err
		}
	}

	usage, err := v.measure()
	if err != nil {
		return err
	}

	if wanted.Size > usage.Left {
		return ErrFull
	}

	left, err := v.share(wanted.Owner, usage)
	if err != nil {
		return err
	}

	if wanted.Size > left {
		return ErrShare
	}

	return nil
}

func (v *Vault) find(id string) (*holder, error) {
	v.mutex.Lock()
	defer v.mutex.Unlock()

	if one, exists := v.transfers[id]; exists {
		return one, nil
	}

	return nil, ErrGone
}

// open finds a transfer that is not over and locks it.
func (v *Vault) open(id string) (*holder, error) {
	one, err := v.find(id)
	if err != nil {
		return nil, err
	}

	one.mutex.Lock()

	if one.ended(v.now()) {
		one.mutex.Unlock()

		return nil, ErrGone
	}

	return one, nil
}

// ForUpload returns a transfer to whoever is sending it.
func (v *Vault) ForUpload(id, proof string) (Transfer, error) {
	one, err := v.open(id)
	if err != nil {
		return Transfer{}, err
	}
	defer one.mutex.Unlock()

	if !matches(proof, one.Upload) {
		return Transfer{}, ErrDenied
	}

	return one.copy(), nil
}

// Append writes the bytes of a body at the end of what is there. When the connection breaks, what came stays.
// An upload that is still writing has to go first: it is a connection that the sender gave up. Interrupt ends this one.
func (v *Vault) Append(id string, offset, length int64, body io.Reader, interrupt func()) (Transfer, error) {
	one, mine, err := v.takeTurn(id, interrupt)
	if err != nil {
		return Transfer{}, err
	}

	defer func() {
		one.mutex.Lock()
		defer one.mutex.Unlock()

		one.turn = nil
		close(mine.done)
	}()

	// Nobody else writes, so the state does not change while the mutex is open.
	one.mutex.Lock()
	state := one.copy()
	one.mutex.Unlock()

	switch {
	case offset != state.Received:
		return state, ErrOffset
	case length > state.Size-offset:
		return state, ErrLong
	}

	written, problem := write(v.path(transfersName, id, contentFile), offset, io.LimitReader(body, length))
	if problem == nil && written < length {
		problem = ErrBroken
	}

	state, err = v.arrive(one, written)

	return state, errors.Join(problem, err)
}

func (v *Vault) takeTurn(id string, interrupt func()) (*holder, *turn, error) {
	mine := &turn{interrupt: interrupt, done: make(chan struct{})}

	for {
		one, err := v.open(id)
		if err != nil {
			return nil, nil, err
		}

		before := one.turn
		if before == nil {
			one.turn = mine
			one.mutex.Unlock()

			return one, mine, nil
		}

		one.mutex.Unlock()
		before.interrupt()
		<-before.done
	}
}

// arrive notes what is on the disk.
func (v *Vault) arrive(one *holder, count int64) (Transfer, error) {
	one.mutex.Lock()
	defer one.mutex.Unlock()

	if one.deleted {
		return Transfer{}, ErrGone
	}

	if count == 0 && !one.Complete() {
		return one.copy(), nil
	}

	next := one.copy()
	next.Received += count
	next.Touched = v.now()

	if next.Complete() && next.Expires.IsZero() {
		next.Expires = next.Touched.Add(next.Keep)
	}

	if err := v.save(&next); err != nil {
		return one.copy(), full(err)
	}

	one.Received, one.Touched, one.Expires = next.Received, next.Touched, next.Expires
	one.arrived.Store(next.Received)

	return one.copy(), nil
}

// write returns how many bytes are safe on the disk.
func write(path string, offset int64, body io.Reader) (int64, error) {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE, disk.Private) //nolint:gosec // the name was checked when the transfer was made
	if err != nil {
		return 0, full(fmt.Errorf("content: %w", err))
	}

	count, problem := copyTo(file, offset, body)
	if err := errors.Join(file.Sync(), file.Close()); err != nil {
		return 0, full(fmt.Errorf("content: %w", err))
	}

	return count, problem
}

func copyTo(file *os.File, offset int64, body io.Reader) (int64, error) {
	var count int64

	block := make([]byte, blockBytes)

	for {
		// A network gives little at a time, and a disk likes to take much.
		length, err := io.ReadFull(body, block)

		written, failure := file.WriteAt(block[:length], offset+count)
		count += int64(written)

		switch {
		case failure != nil:
			return count, full(fmt.Errorf("content: %w", failure))
		case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
			return count, nil
		case err != nil:
			return count, fmt.Errorf("%w: %w", ErrBroken, err)
		}
	}
}

// full says it plainly when the disk has no room.
func full(err error) error {
	if disk.Full(err) {
		return errors.Join(ErrFull, err)
	}

	return err
}

// Remove deletes a transfer.
func (v *Vault) Remove(id string) error {
	one, err := v.find(id)
	if err != nil {
		return err
	}

	return v.drop(one, "deleted")
}

func (v *Vault) drop(one *holder, why string) error {
	one.mutex.Lock()

	if !one.deleted {
		one.deleted = true
		close(one.gone)
	}

	writing := one.turn
	one.mutex.Unlock()

	if writing != nil {
		writing.interrupt()
		<-writing.done
	}

	// Without its state nothing brings the transfer back, whatever happens next.
	directory := v.path(transfersName, one.ID)
	if err := os.Remove(v.path(transfersName, one.ID, stateFile)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return v.stays(one.ID, err)
	}

	if err := os.RemoveAll(directory); err != nil {
		return v.stays(one.ID, err)
	}

	if _, err := os.Lstat(directory); !errors.Is(err, os.ErrNotExist) {
		return v.stays(one.ID, ErrTaken)
	}

	if err := disk.Sync(v.path(transfersName)); err != nil {
		return v.stays(one.ID, err)
	}

	v.forget(one.ID)
	v.options.Log.Info("a transfer is gone", "transfer", one.ID, "why", why)

	return nil
}

// stays says that a transfer is still on the disk. It is out of reach, and the next sweep tries again.
func (v *Vault) stays(id string, err error) error {
	v.options.Log.Error("a transfer is not deleted, it is tried again", "transfer", id, "error", err)

	return fmt.Errorf("not deleted: %w", err)
}
