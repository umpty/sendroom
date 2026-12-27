package vault

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"slices"
	"time"

	"github.com/umpty/sendroom/internal/disk"
)

// Request lets somebody without a key send files.
type Request struct {
	ID    string `json:"id"`
	Owner string `json:"owner"`
	// Send and Inbox are the hashes of the proofs that let somebody send, and read what was sent.
	Send  string `json:"send"`
	Inbox string `json:"inbox"`
	// Card is sealed for whoever has the link. The server cannot read it.
	Card    []byte    `json:"card"`
	Created time.Time `json:"created"`
	Expires time.Time `json:"expires"`
	// Keep is how long each transfer stays after it is complete.
	Keep time.Duration `json:"keep"`
	// Bytes and Transfers are how much there can be at a time.
	Bytes     int64 `json:"bytes"`
	Transfers int   `json:"transfers"`
}

// Open tells whether the request still takes files.
func (r *Request) Open(now time.Time) bool { return now.Before(r.Expires) }

// CreateRequest stores a request. The same call again changes nothing.
func (v *Vault) CreateRequest(wanted *Request) (Request, error) {
	v.mutex.Lock()
	defer v.mutex.Unlock()

	if found, exists := v.requests[wanted.ID]; exists {
		if found.Send != wanted.Send || found.Inbox != wanted.Inbox {
			return Request{}, ErrTaken
		}

		return *found, nil
	}

	request := *wanted
	request.Created = v.now()
	request.Expires = request.Created.Add(request.Keep)

	if err := disk.WriteJSON(v.path(requestsName, request.ID+".json"), &request); err != nil {
		return Request{}, full(err)
	}

	v.requests[request.ID] = &request

	return request, nil
}

// Request returns a request, also when it takes no more but holds something.
func (v *Vault) Request(id string) (Request, error) {
	v.mutex.Lock()
	defer v.mutex.Unlock()

	return v.asked(id)
}

func (v *Vault) asked(id string) (Request, error) {
	request, exists := v.requests[id]
	if !exists || !request.Open(v.now()) && v.inside(id) == 0 {
		return Request{}, ErrGone
	}

	return *request, nil
}

// inside counts what a request holds. The caller holds the mutex.
func (v *Vault) inside(id string) int {
	count := 0

	for _, one := range v.transfers {
		if one.Request == id {
			count++
		}
	}

	return count
}

// Room is what a request still takes.
type Room struct {
	Bytes     int64
	Transfers int
}

// ForSending returns a request to whoever has the link to send, and how much it still takes.
func (v *Vault) ForSending(id, proof string) (Request, Room, error) {
	v.mutex.Lock()
	defer v.mutex.Unlock()

	request, err := v.asked(id)
	if err != nil {
		return Request{}, Room{}, err
	}

	if !matches(proof, request.Send) {
		return Request{}, Room{}, ErrDenied
	}

	if !request.Open(v.now()) {
		return Request{}, Room{}, ErrClosed
	}

	room := v.room(&request)

	return request, room, nil
}

func (v *Vault) room(request *Request) Room {
	room := Room{Bytes: request.Bytes, Transfers: request.Transfers}

	for _, one := range v.transfers {
		if one.Request == request.ID {
			room.Bytes -= one.Size
			room.Transfers--
		}
	}

	return room
}

// takes checks that a request has room for a transfer. The caller holds the mutex.
func (v *Vault) takes(wanted *Transfer) error {
	request, err := v.asked(wanted.Request)
	if err != nil {
		return err
	}

	if !request.Open(v.now()) {
		return ErrClosed
	}

	if room := v.room(&request); room.Transfers < 1 || room.Bytes < wanted.Size {
		return ErrQuota
	}

	return nil
}

// ForInbox returns a request with everything that was sent to it, the oldest first.
func (v *Vault) ForInbox(id, proof string) (Request, []Transfer, error) {
	request, err := v.Request(id)
	if err != nil {
		return Request{}, nil, err
	}

	if !matches(proof, request.Inbox) {
		return Request{}, nil, ErrDenied
	}

	return request, v.pick(func(one *Transfer) bool { return one.Request == id }), nil
}

// Owned returns what a key sent and asked for, the oldest first.
func (v *Vault) Owned(owner string) ([]Transfer, []Request) {
	var requests []Request

	v.mutex.Lock()

	for id, request := range v.requests {
		if _, err := v.asked(id); err == nil && request.Owner == owner {
			requests = append(requests, *request)
		}
	}

	v.mutex.Unlock()
	slices.SortFunc(requests, func(one, other Request) int {
		return cmp.Or(one.Created.Compare(other.Created), cmp.Compare(one.ID, other.ID))
	})

	return v.pick(func(one *Transfer) bool { return one.Owner == owner }), requests
}

func (v *Vault) pick(wanted func(*Transfer) bool) []Transfer {
	var found []Transfer

	for _, one := range v.all() {
		one.mutex.Lock()

		if !one.ended(v.now()) && wanted(&one.Transfer) {
			found = append(found, one.copy())
		}

		one.mutex.Unlock()
	}

	slices.SortFunc(found, func(one, other Transfer) int {
		return cmp.Or(one.Created.Compare(other.Created), cmp.Compare(one.ID, other.ID))
	})

	return found
}

// RemoveRequest deletes a request with everything that was sent to it.
func (v *Vault) RemoveRequest(id string) error {
	v.mutex.Lock()

	request, exists := v.requests[id]
	if !exists {
		v.mutex.Unlock()

		return ErrGone
	}

	// From here on it takes nothing. A server that is killed now finds it closed.
	closed := *request
	closed.Expires = v.now()

	if err := disk.WriteJSON(v.path(requestsName, id+".json"), &closed); err != nil {
		// Deleting it makes room on a disk that is full.
		v.options.Log.Warn("a request is deleted without closing it first", "request", id, "error", err)
	}

	v.requests[id] = &closed
	v.mutex.Unlock()

	var problems []error

	for _, one := range v.all() {
		if one.Request == id {
			problems = append(problems, v.drop(one, "deleted with its request"))
		}
	}

	if err := errors.Join(problems...); err != nil {
		return err
	}

	v.mutex.Lock()
	defer v.mutex.Unlock()

	if err := os.Remove(v.path(requestsName, id+".json")); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("request: %w", err)
	}

	delete(v.requests, id)

	return disk.Sync(v.path(requestsName)) //nolint:wrapcheck // it names the directory
}
