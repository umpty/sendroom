// Package vault keeps sealed files on the disk until they expire. It cannot open them.
//
// Every transfer has a directory with its state and its bytes. All state is in memory too, and written before it is
// told to anybody.
package vault

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/umpty/sendroom/internal/disk"
)

const (
	formatVersion = "1"
	formatFile    = "format"
	lockFile      = "server.lock"
	transfersName = "transfers"
	requestsName  = "requests"
	stateFile     = "state.json"
	contentFile   = "content"

	// IdleUpload is how long an upload that is not finished waits for its next byte.
	IdleUpload = 24 * time.Hour
	// IdleDownload is how long a download that began can stand still and go on.
	IdleDownload = time.Hour
	sweepEvery   = 30 * time.Second
)

// The reasons to say no.
var (
	ErrGone    = errors.New("there is nothing here, or not any more")
	ErrDenied  = errors.New("the proof is wrong")
	ErrTyped   = errors.New("the password is wrong")
	ErrTaken   = errors.New("this name is taken")
	ErrFull    = errors.New("the server has no room for this")
	ErrShare   = errors.New("one key cannot take more of the room, others have one too")
	ErrOffset  = errors.New("the upload is at another place")
	ErrLong    = errors.New("more bytes than were announced")
	ErrPartial = errors.New("the upload is not complete")
	ErrUsed    = errors.New("the link has no downloads left")
	ErrQuota   = errors.New("the request takes no more")
	ErrClosed  = errors.New("the request is closed")
	ErrBroken  = errors.New("the connection ended")
	errNewer   = errors.New("the data was written by a newer version of sendroom, which is needed to read it")
)

// Options say where the files are and how much room they can take.
type Options struct {
	Directory string
	// MaxStorage is for all files together, or 0 for no limit but the disk.
	MaxStorage int64
	// MinFree is what stays free on the disk.
	MinFree int64
	// KeyShare is how much of all room the transfers of one key can take, in percent, when there are more keys. Zero is
	// all of it.
	KeyShare int64
	Now      func() time.Time
	Log      *slog.Logger
}

// Vault is an open directory.
type Vault struct {
	options Options
	lock    *os.File

	Keys     *Keys
	Sessions *Sessions

	// The mutex guards the maps. That of a holder is never taken before it.
	mutex     sync.Mutex
	transfers map[string]*holder
	requests  map[string]*Request
}

// Hash is how a proof is stored. All of them are random and long, so that nothing slower is needed.
func Hash(proof string) string {
	sum := sha256.Sum256([]byte(proof))

	return hex.EncodeToString(sum[:])
}

func matches(proof, hash string) bool {
	return hash != "" && subtle.ConstantTimeCompare([]byte(Hash(proof)), []byte(hash)) == 1
}

// Open takes a directory, and makes it when it is not there.
func Open(options *Options) (*Vault, error) {
	vault := &Vault{options: *options, transfers: map[string]*holder{}, requests: map[string]*Request{}}

	for _, name := range []string{"", transfersName, requestsName} {
		if err := os.MkdirAll(vault.path(name), disk.PrivateRoom); err != nil {
			return nil, fmt.Errorf("data: %w", err)
		}
	}

	lock, err := disk.Lock(vault.path(lockFile), false)
	if err != nil {
		return nil, err //nolint:wrapcheck // it names the file
	}

	vault.lock = lock
	if err := vault.load(); err != nil {
		return nil, errors.Join(err, lock.Close())
	}

	return vault, nil
}

// Close lets go of the directory.
func (v *Vault) Close() error {
	if err := v.lock.Close(); err != nil {
		return fmt.Errorf("data: %w", err)
	}

	return nil
}

func (v *Vault) path(parts ...string) string {
	return filepath.Join(append([]string{v.options.Directory}, parts...)...)
}

// now is the time on the wall, because a link promises a date.
func (v *Vault) now() time.Time { return v.options.Now().UTC().Round(0) }

func (v *Vault) load() error {
	version, err := os.ReadFile(v.path(formatFile))

	switch {
	case errors.Is(err, os.ErrNotExist):
		if problem := disk.WriteFile(v.path(formatFile), []byte(formatVersion+"\n")); problem != nil {
			return problem //nolint:wrapcheck // it names the file
		}
	case err != nil:
		return fmt.Errorf("data: %w", err)
	case strings.TrimSpace(string(version)) != formatVersion:
		return errNewer
	}

	if v.Keys, err = OpenKeys(v.options.Directory, v.options.Now); err != nil {
		return err
	}

	if v.Sessions, err = openSessions(v.path("sessions.json"), v.options.Now); err != nil {
		return err
	}

	if err := v.loadRequests(); err != nil {
		return err
	}

	return v.loadTransfers()
}

func (v *Vault) loadRequests() error {
	entries, err := os.ReadDir(v.path(requestsName))
	if err != nil {
		return fmt.Errorf("requests: %w", err)
	}

	for _, entry := range entries {
		if disk.Unfinished(entry.Name()) {
			v.discard(v.path(requestsName, entry.Name()))

			continue
		}

		id, found := strings.CutSuffix(entry.Name(), ".json")
		if !found || !isName(id) {
			v.foreign(v.path(requestsName, entry.Name()))

			continue
		}

		request := &Request{}
		if err := disk.ReadJSON(v.path(requestsName, entry.Name()), request); err != nil {
			return err //nolint:wrapcheck // it names the file
		}

		v.requests[id] = request
	}

	return nil
}

func (v *Vault) loadTransfers() error {
	entries, err := os.ReadDir(v.path(transfersName))
	if err != nil {
		return fmt.Errorf("transfers: %w", err)
	}

	for _, entry := range entries {
		id := entry.Name()
		state := &Transfer{}

		if !entry.IsDir() || !isName(id) {
			v.foreign(v.path(transfersName, id))

			continue
		}

		err := disk.ReadJSON(v.path(transfersName, id, stateFile), state)
		if errors.Is(err, os.ErrNotExist) {
			// It was being made or being deleted. In both cases nobody was told that it is there.
			v.discard(v.path(transfersName, id))

			continue
		}

		if err != nil {
			return err //nolint:wrapcheck // it names the file
		}

		one := newHolder(state)
		for _, hash := range one.Downloads {
			one.seen[hash] = v.now()
		}

		v.transfers[id] = one
	}

	return nil
}

// isName tells whether the server made a file or a directory of this name.
func isName(text string) bool { return regexp.MustCompile(`^[a-z2-7]{26}$`).MatchString(text) }

// foreign leaves something alone that the server did not make, such as what a file manager writes everywhere.
func (v *Vault) foreign(path string) {
	v.options.Log.Warn("this does not belong to sendroom and is left alone", "path", path)
}

// discard removes something that nobody knows, and says so when it stays.
func (v *Vault) discard(path string) {
	if err := os.RemoveAll(path); err != nil {
		v.options.Log.Error("something is not deleted", "path", path, "error", err)
	}
}

// Run deletes what is over until the context ends.
func (v *Vault) Run(ctx context.Context) {
	ticker := time.NewTicker(sweepEvery)
	defer ticker.Stop()

	for {
		v.Sweep()

		select {
		case <-ticker.C:
		case <-ctx.Done():
			return
		}
	}
}

// Sweep deletes everything that is over. Nobody could get at it any more, but it was still on the disk.
func (v *Vault) Sweep() {
	for _, one := range v.all() {
		if one.over(v.now()) {
			if v.drop(one, "expired") != nil {
				// It is in the log, and the next sweep tries again.
				continue
			}
		}
	}

	v.mutex.Lock()
	defer v.mutex.Unlock()

	for id, request := range v.requests {
		if request.Open(v.now()) || v.inside(id) > 0 {
			continue
		}

		if err := os.Remove(v.path(requestsName, id+".json")); err != nil && !errors.Is(err, os.ErrNotExist) {
			v.options.Log.Error("a request is not deleted", "request", id, "error", err)

			continue
		}

		delete(v.requests, id)
	}

	if err := v.Sessions.sweep(); err != nil {
		v.options.Log.Error("old sessions are not deleted", "error", err)
	}
}

func (v *Vault) all() []*holder {
	v.mutex.Lock()
	defer v.mutex.Unlock()

	found := make([]*holder, 0, len(v.transfers))
	for _, one := range v.transfers {
		found = append(found, one)
	}

	return found
}

// Usage is how much room there is.
type Usage struct {
	// Used is what all transfers take, also the part that is still to come.
	Used int64
	// Left is how much can still be sent.
	Left int64
}

// Allowance is how much a key can still send.
func (v *Vault) Allowance(owner string) (int64, error) {
	v.mutex.Lock()
	defer v.mutex.Unlock()

	usage, err := v.measure()
	if err != nil {
		return 0, err
	}

	left, err := v.share(owner, usage)

	return min(usage.Left, left), err
}

// share is how much a key can still take before others have too little. The caller holds the mutex.
func (v *Vault) share(owner string, usage Usage) (int64, error) {
	const all = 100

	keys, err := v.Keys.List()
	if err != nil || len(keys) < 2 || v.options.KeyShare == 0 {
		return math.MaxInt64, err
	}

	var held int64

	for _, one := range v.transfers {
		if one.Owner == owner {
			held += one.Size
		}
	}

	return max((usage.Used+usage.Left)/all*v.options.KeyShare-held, 0), nil
}

// Usage measures the disk.
func (v *Vault) Usage() (Usage, error) {
	v.mutex.Lock()
	defer v.mutex.Unlock()

	return v.measure()
}

func (v *Vault) measure() (Usage, error) {
	available, err := disk.Free(v.options.Directory)
	if err != nil {
		return Usage{}, fmt.Errorf("free space: %w", err)
	}

	var used, coming int64

	for _, one := range v.transfers {
		used += one.Size
		coming += one.Size - one.arrived.Load()
	}

	left := available - v.options.MinFree - coming
	if v.options.MaxStorage > 0 {
		left = min(left, v.options.MaxStorage-used)
	}

	return Usage{Used: used, Left: max(left, 0)}, nil
}
