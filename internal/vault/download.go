package vault

import (
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/umpty/sendroom/internal/disk"
)

// ForReading returns a transfer to whoever has its link, or the inbox of its request.
func (v *Vault) ForReading(id, proof string) (Transfer, error) {
	one, err := v.openForReading(id, proof)
	if err != nil {
		return Transfer{}, err
	}
	defer one.mutex.Unlock()

	return one.copy(), nil
}

// parts takes the proof of a receiver apart: that he has the link, and that he has its password too.
func parts(proof string) (link, access string) {
	link, access, _ = strings.Cut(proof, ".")

	return link, access
}

// knows checks that somebody has the link of a transfer, or that of the inbox it is in. Nobody can guess those.
func (v *Vault) knows(one *holder, proof string) error {
	hash := one.Link

	link, _ := parts(proof)
	if one.Request != "" {
		request, err := v.Request(one.Request)
		if err != nil {
			return err
		}

		link, hash = proof, request.Inbox
	}

	if !matches(link, hash) {
		return ErrDenied
	}

	return nil
}

// Knock tells whether somebody has the link of a transfer, whatever the password is.
func (v *Vault) Knock(id, proof string) error {
	one, err := v.find(id)
	if err != nil {
		return err
	}

	return v.knows(one, proof)
}

// Began tells whether a ticket belongs to a download that is under way. Only somebody who knew the password has one.
func (v *Vault) Began(id, ticket string) bool {
	one, err := v.open(id)
	if err != nil {
		return false
	}
	defer one.mutex.Unlock()

	return one.live(Hash(ticket), v.now())
}

// openForReading returns a transfer that is complete, locked.
func (v *Vault) openForReading(id, proof string) (*holder, error) {
	found, err := v.find(id)
	if err != nil {
		return nil, err
	}

	if problem := v.knows(found, proof); problem != nil {
		return nil, problem
	}

	if _, access := parts(proof); found.Request == "" && !matches(access, found.Access) {
		return nil, ErrTyped
	}

	one, err := v.open(id)
	if err != nil {
		return nil, err
	}

	if !one.Complete() {
		one.mutex.Unlock()

		return nil, ErrPartial
	}

	return one, nil
}

// Start counts a download. Whoever downloads chooses the ticket and gives its hash, so asking again after a broken
// connection counts once.
func (v *Vault) Start(id, proof, hash string) (Transfer, error) {
	one, err := v.openForReading(id, proof)
	if err != nil {
		return Transfer{}, err
	}
	defer one.mutex.Unlock()

	now := v.now()
	if one.live(hash, now) {
		one.seen[hash] = now

		return one.copy(), nil
	}

	if one.Limit > 0 && one.Used >= one.Limit {
		return Transfer{}, ErrUsed
	}

	next := one.copy()
	next.Used++
	next.Downloads = append(slices.DeleteFunc(next.Downloads, func(other string) bool { return !one.live(other, now) }), hash)

	if err := v.note(&next); err != nil {
		return Transfer{}, full(err)
	}

	one.Used, one.Downloads = next.Used, next.Downloads
	one.seen[hash] = now

	return one.copy(), nil
}

// note writes down a download. Without a limit the number only informs, so a full disk does not stop anybody.
func (v *Vault) note(one *Transfer) error {
	err := v.save(one)
	if one.Limit == 0 && disk.Full(err) {
		v.options.Log.Warn("the disk is full, a download is not written down", "id", one.ID)

		return nil
	}

	return err
}

// Finish ends a download. After the last one the transfer is deleted.
func (v *Vault) Finish(id, ticket string) error {
	one, err := v.open(id)
	if err != nil {
		return err
	}

	hash := Hash(ticket)
	next := one.copy()
	next.Downloads = slices.DeleteFunc(next.Downloads, func(other string) bool { return other == hash })

	if len(next.Downloads) == len(one.Downloads) {
		one.mutex.Unlock()

		return ErrDenied
	}

	// A disk that is full does not keep a download open. After a restart it could go on for an hour, which harms nobody.
	if err = v.note(&next); disk.Full(err) {
		err = nil
	}

	if err == nil {
		one.Downloads = next.Downloads
	}

	over := one.ended(v.now())
	one.mutex.Unlock()

	if over {
		return errors.Join(err, v.drop(one, "all downloads are used"))
	}

	return err
}

// Content reads a transfer until it is deleted.
type Content struct {
	io.ReadSeeker

	file  *os.File
	leave func()
	gone  chan struct{}
}

// Read fails as soon as the transfer is deleted.
func (c *Content) Read(into []byte) (int, error) {
	select {
	case <-c.gone:
		return 0, ErrGone
	default:
		return c.ReadSeeker.Read(into) //nolint:wrapcheck // io.EOF has to stay what it is
	}
}

// Close ends the reading.
func (c *Content) Close() error {
	c.leave()

	if err := c.file.Close(); err != nil {
		return fmt.Errorf("content: %w", err)
	}

	return nil
}

// List opens the sealed list of files. It does not count.
func (v *Vault) List(id, proof string) (*Content, error) {
	one, err := v.openForReading(id, proof)
	if err != nil {
		return nil, err
	}
	defer one.mutex.Unlock()

	return v.section(one, 0, one.Index, func() {})
}

// Content opens the sealed files for a download that was counted.
func (v *Vault) Content(id, ticket string) (*Content, error) {
	one, err := v.open(id)
	if err != nil {
		return nil, err
	}
	defer one.mutex.Unlock()

	hash := Hash(ticket)
	if !one.live(hash, v.now()) {
		return nil, ErrDenied
	}

	one.reading[hash]++

	content, err := v.section(one, one.Index, one.Size-one.Index, func() {
		one.mutex.Lock()
		defer one.mutex.Unlock()

		one.reading[hash]--
		one.seen[hash] = v.now()
	})
	if err != nil {
		one.reading[hash]--
	}

	return content, err
}

func (v *Vault) section(one *holder, offset, length int64, leave func()) (*Content, error) {
	file, err := os.Open(v.path(transfersName, one.ID, contentFile))
	if err != nil {
		return nil, fmt.Errorf("content: %w", err)
	}

	return &Content{ReadSeeker: io.NewSectionReader(file, offset, length), file: file, leave: leave, gone: one.gone}, nil
}
