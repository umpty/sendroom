package api

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/umpty/sendroom/internal/vault"
)

const (
	largestCard   = 8 << 10
	mostTransfers = 1000
)

func viewRequest(one *vault.Request) *Request {
	return &Request{
		ID: one.ID, Created: one.Created, Expires: one.Expires, Keep: int64(one.Keep / time.Second), Bytes: one.Bytes, Transfers: one.Transfers,
	}
}

func (a *API) createRequest(writer http.ResponseWriter, request *http.Request, key *vault.Key) error {
	name, err := id(request, "id")
	if err != nil {
		return err
	}

	var wanted NewRequest
	if problem := read(writer, request, &wanted); problem != nil {
		return problem
	}

	if problem := wanted.check(); problem != nil {
		return problem
	}

	keep, err := a.keep(wanted.Keep)
	if err != nil {
		return err
	}

	created, err := a.options.Vault.CreateRequest(&vault.Request{
		ID: name, Owner: key.ID, Send: wanted.SendHash, Inbox: wanted.InboxHash, Card: wanted.Card, Keep: keep, Bytes: wanted.Bytes, Transfers: wanted.Transfers,
	})
	if err != nil {
		return err //nolint:wrapcheck // it is turned into an answer
	}

	a.reply(writer, http.StatusCreated, viewRequest(&created))

	return nil
}

func (n *NewRequest) check() error {
	switch {
	case !validHash(n.SendHash) || !validHash(n.InboxHash):
		return invalid("send_hash and inbox_hash are two SHA-256")
	case n.SendHash == n.InboxHash:
		return invalid("send_hash and inbox_hash are the same")
	case len(n.Card) == 0 || len(n.Card) > largestCard:
		return invalid("card is missing or too long")
	case !between(n.Bytes, 1, largestTransfer):
		return invalid("bytes is missing or too large")
	case !between(int64(n.Transfers), 1, mostTransfers):
		return invalid("transfers is 1 to " + strconv.Itoa(mostTransfers))
	default:
		return nil
	}
}

func between(number, least, most int64) bool { return number >= least && number <= most }

func (a *API) listRequests(writer http.ResponseWriter, request *http.Request, key *vault.Key) error {
	_, requests := a.options.Vault.Owned(key.ID)
	chosen, next := page(requests, request, func(one *vault.Request) (time.Time, string) { return one.Created, one.ID })
	list := &Requests{Requests: make([]Request, 0, len(chosen)), Next: next}

	for index := range chosen {
		list.Requests = append(list.Requests, *viewRequest(&chosen[index]))
	}

	a.reply(writer, http.StatusOK, list)

	return nil
}

func (a *API) deleteRequest(writer http.ResponseWriter, request *http.Request, key *vault.Key) error {
	name, err := id(request, "id")
	if err != nil {
		return err
	}

	found, err := a.options.Vault.Request(name)
	if err != nil {
		return err //nolint:wrapcheck // it is turned into an answer
	}

	if found.Owner != key.ID {
		return vault.ErrGone
	}

	if err := a.options.Vault.RemoveRequest(name); err != nil {
		return err //nolint:wrapcheck // it is turned into an answer
	}

	writer.WriteHeader(http.StatusNoContent)

	return nil
}

// sending returns a request to somebody who may send to it. It takes nothing any more when its key was taken away.
func (a *API) sending(request *http.Request, name string) (vault.Request, vault.Room, error) {
	found, room, err := a.options.Vault.ForSending(name, bearer(request))
	if err != nil {
		return vault.Request{}, vault.Room{}, err //nolint:wrapcheck // it is turned into an answer
	}

	if _, err = a.options.Vault.Keys.ByID(found.Owner); errors.Is(err, vault.ErrDenied) {
		err = vault.ErrClosed
	}

	return found, room, err
}

func (a *API) invitation(writer http.ResponseWriter, request *http.Request) error {
	name, err := id(request, "id")
	if err != nil {
		return err
	}

	found, room, err := a.sending(request, name)
	if err != nil {
		return err
	}

	a.reply(writer, http.StatusOK, &Invitation{Card: found.Card, Expires: found.Expires, Bytes: max(room.Bytes, 0), Transfers: max(room.Transfers, 0)})

	return nil
}

func (a *API) createForRequest(writer http.ResponseWriter, request *http.Request) error {
	name, err := id(request, "id")
	if err != nil {
		return err
	}

	transfer, err := id(request, "transfer")
	if err != nil {
		return err
	}

	found, _, err := a.sending(request, name)
	if err != nil {
		return err
	}

	leave, err := place(a.others, name, request)
	if err != nil {
		return err
	}
	defer leave()

	var wanted NewTransfer
	if err := read(writer, request, &wanted); err != nil {
		return err
	}

	if wanted.LinkHash != "" || wanted.AccessHash != "" || wanted.Keep != 0 || wanted.Downloads != 0 {
		return invalid("the request decides who reads this and for how long")
	}

	return a.create(writer, &wanted, &vault.Transfer{ID: transfer, Owner: found.Owner, Request: name, Keep: found.Keep})
}

func (a *API) inbox(writer http.ResponseWriter, request *http.Request) error {
	name, err := id(request, "id")
	if err != nil {
		return err
	}

	_, transfers, err := a.options.Vault.ForInbox(name, bearer(request))
	if err != nil {
		return err //nolint:wrapcheck // it is turned into an answer
	}

	a.reply(writer, http.StatusOK, pageOf(transfers, request))

	return nil
}
