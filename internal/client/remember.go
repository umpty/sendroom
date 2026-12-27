package client

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/umpty/sendroom/internal/api"
	"github.com/umpty/sendroom/internal/disk"
	"github.com/umpty/sendroom/internal/format"
	"github.com/umpty/sendroom/internal/vault"
)

const (
	stateName   = "state.json"
	indexName   = "index"
	journalName = "pieces"
	lockName    = "lock"
	// longestUpload is after how long an upload that nobody goes on with is forgotten here.
	longestUpload = 30 * 24 * time.Hour
)

var errNotSame = errors.New("the files changed since this upload began. It was given up, send them again")

// upload is what has to be known to go on with an upload after a restart. It can open what is sent, so it is kept
// where only its owner can read it, and deleted at the end.
type upload struct {
	ID     string `json:"id"`
	Server string `json:"server"`
	// Secret is that of the link, and Proof the right to send the bytes.
	Secret    string        `json:"secret"`
	Proof     string        `json:"proof"`
	Access    string        `json:"access"`
	Password  bool          `json:"password"`
	Sealer    []byte        `json:"sealer"`
	Files     []Source      `json:"files"`
	Request   string        `json:"request,omitempty"`
	Keep      time.Duration `json:"keep"`
	Downloads int           `json:"downloads"`
	Created   time.Time     `json:"created"`

	directory string
	index     []byte
	seals     *format.Sealer
	lock      *os.File
	// journal has the hash of every piece that was sealed, and pieces what is in it.
	journal *os.File
	pieces  [][sha256.Size]byte
}

func newUpload(server string, wanted *Sending, secret format.Secret, room *format.Room, index []byte, sealer *format.Sealer) (*upload, error) {
	one := &upload{
		ID: format.NewID(), Server: server, Secret: secret.Text(), Proof: format.NewSecret().Text(), Access: vault.Hash(room.Access), Password: wanted.Password != "",
		Sealer: sealer.Save(), Files: wanted.Files, Keep: wanted.Keep, Downloads: wanted.Downloads, Created: time.Now().UTC(),
		index: index, seals: sealer,
	}

	if wanted.Request != nil {
		one.Request = wanted.Request.ID
	}

	if wanted.States == "" {
		return one, nil
	}

	one.directory = filepath.Join(wanted.States, one.ID)

	err := one.save()

	return one, err
}

func (u *upload) path(name string) string { return filepath.Join(u.directory, name) }

func (u *upload) save() error {
	if err := os.MkdirAll(u.directory, disk.PrivateRoom); err != nil {
		return fmt.Errorf("state: %w", err)
	}

	lock, err := disk.Lock(u.path(lockName), false)
	if err != nil {
		return fmt.Errorf("state: %w", err)
	}

	u.lock = lock

	if err := errors.Join(disk.WriteFile(u.path(indexName), u.index), disk.WriteJSON(u.path(stateName), u), u.openJournal()); err != nil {
		return errors.Join(fmt.Errorf("state: %w", err), u.forget())
	}

	return nil
}

func (u *upload) openJournal() error {
	journal, err := os.OpenFile(u.path(journalName), os.O_RDWR|os.O_CREATE, disk.Private)
	if err != nil {
		return fmt.Errorf("state: %w", err)
	}

	u.journal = journal

	content, err := io.ReadAll(journal)
	if err != nil {
		return fmt.Errorf("state: %w", err)
	}

	// A hash that was cut short is of a piece of which no byte left.
	for piece := range slices.Chunk(content, sha256.Size) {
		if len(piece) == sha256.Size {
			u.pieces = append(u.pieces, [sha256.Size]byte(piece))
		}
	}

	return nil
}

// vouch makes sure that a number is never used for two texts. It returns when the hash is on the disk.
func (u *upload) vouch(number int, hash [sha256.Size]byte) error {
	if number < len(u.pieces) {
		if u.pieces[number] != hash {
			return errNotSame
		}

		return nil
	}

	if u.journal != nil {
		if _, err := u.journal.WriteAt(hash[:], int64(number)*sha256.Size); err != nil {
			return fmt.Errorf("state: %w", err)
		}

		if err := u.journal.Sync(); err != nil {
			return fmt.Errorf("state: %w", err)
		}
	}

	u.pieces = append(u.pieces, hash)

	return nil
}

// let go of the files, so that another run can go on.
func (u *upload) leave() error {
	var problems []error

	for _, file := range []*os.File{u.journal, u.lock} {
		if file != nil {
			problems = append(problems, file.Close())
		}
	}

	u.journal, u.lock = nil, nil

	return errors.Join(problems...)
}

// forget deletes what is remembered.
func (u *upload) forget() error {
	err := u.leave()

	if u.directory != "" {
		err = errors.Join(err, os.RemoveAll(u.directory))
	}

	if err != nil {
		return fmt.Errorf("state: %w", err)
	}

	return nil
}

func (u *upload) total() int64 {
	var total int64
	for _, file := range u.Files {
		total += file.Size
	}

	return total
}

func (u *upload) padded() int64 { return format.Padded(u.total()) }

func (u *upload) size() int64 { return int64(len(u.index)) + u.seals.Size(u.padded()) }

func (u *upload) link(server string) *format.Link {
	secret, err := format.ParseSecret(u.Secret)
	if err != nil {
		return nil
	}

	return &format.Link{Server: server, Kind: format.Transfer, ID: u.ID, Secret: secret, Password: u.Password}
}

// resume finds an unfinished upload of the same files that the server still has.
func (c *Client) resume(ctx context.Context, wanted *Sending) (*upload, *api.Transfer, error) {
	if wanted.States == "" {
		return nil, nil, nil
	}

	entries, err := os.ReadDir(wanted.States)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, nil
	}

	if err != nil {
		return nil, nil, fmt.Errorf("state: %w", err)
	}

	for _, entry := range entries {
		one := recall(filepath.Join(wanted.States, entry.Name()))
		if one == nil {
			continue
		}

		state, err := c.goesOn(ctx, one, wanted)
		if state != nil || err != nil {
			return one, state, err
		}
	}

	return nil, nil, nil
}

// goesOn asks the server for the state of an upload. Without an answer and without an error it is another upload, or
// one that is over, which is then forgotten.
func (c *Client) goesOn(ctx context.Context, one *upload, wanted *Sending) (*api.Transfer, error) {
	if !one.continues(c.server, wanted) {
		if time.Since(one.Created) > longestUpload {
			return nil, one.forget()
		}

		return nil, one.leave()
	}

	state := &api.Transfer{}

	err := c.exchange(ctx, http.MethodGet, "transfers/"+one.ID+"/upload", one.Proof, nil, state)
	if err == nil && state.Size == one.size() {
		return state, nil
	}

	if err != nil && !Is(err, api.TypeGone) && !Is(err, api.TypeDenied) {
		return nil, errors.Join(err, one.leave())
	}

	return nil, one.forget()
}

// recall reads what is remembered of an upload, or nothing when another program is busy with it or it is damaged.
func recall(directory string) *upload {
	lock, err := disk.Lock(filepath.Join(directory, lockName), false)
	if err != nil {
		return nil
	}

	one := &upload{}

	err = disk.ReadJSON(filepath.Join(directory, stateName), one)
	one.directory, one.lock = directory, lock

	if err == nil {
		one.index, err = os.ReadFile(one.path(indexName))
	}

	if err == nil {
		one.seals, err = format.RestoreSealer(one.Sealer)
	}

	if err == nil {
		err = one.openJournal()
	}

	if err != nil {
		// Without all of it nobody can go on.
		if one.forget() != nil {
			return nil
		}

		return nil
	}

	return one
}

func (u *upload) continues(server string, wanted *Sending) bool {
	request := ""
	if wanted.Request != nil {
		request = wanted.Request.ID
	}

	if u.Server != server || u.Request != request || u.Keep != wanted.Keep || u.Downloads != wanted.Downloads || !slices.EqualFunc(u.Files, wanted.Files, same) {
		return false
	}

	secret, err := format.ParseSecret(u.Secret)
	if err != nil {
		return false
	}

	// Another password would open nothing.
	room, err := secret.Room(wanted.Password)

	return err == nil && vault.Hash(room.Access) == u.Access
}

func same(one, other Source) bool {
	return one.Place == other.Place && one.Path == other.Path && one.Size == other.Size && one.Modified.Equal(other.Modified)
}
