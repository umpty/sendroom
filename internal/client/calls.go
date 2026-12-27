package client

import (
	"context"
	"net/http"
	"time"

	"filippo.io/age"

	"github.com/umpty/sendroom/internal/api"
	"github.com/umpty/sendroom/internal/format"
	"github.com/umpty/sendroom/internal/vault"
)

// Account asks who a key belongs to.
func (c *Client) Account(ctx context.Context, key string) (*api.Account, error) {
	account := &api.Account{}

	return account, c.exchange(ctx, http.MethodGet, "session", key, nil, account)
}

// Transfers returns everything that was sent with a key.
func (c *Client) Transfers(ctx context.Context, key string) ([]api.Transfer, error) {
	return c.pages(ctx, "transfers", key)
}

func (c *Client) pages(ctx context.Context, path, proof string) ([]api.Transfer, error) {
	var all []api.Transfer

	for after := ""; ; {
		var page api.Transfers
		if err := c.exchange(ctx, http.MethodGet, path+"?after="+after, proof, nil, &page); err != nil {
			return nil, err
		}

		all = append(all, page.Transfers...)

		if after = page.Next; after == "" {
			return all, nil
		}
	}
}

// Requests returns all requests that were made with a key.
func (c *Client) Requests(ctx context.Context, key string) ([]api.Request, error) {
	var all []api.Request

	for after := ""; ; {
		var page api.Requests
		if err := c.exchange(ctx, http.MethodGet, "requests?after="+after, key, nil, &page); err != nil {
			return nil, err
		}

		all = append(all, page.Requests...)

		if after = page.Next; after == "" {
			return all, nil
		}
	}
}

// Delete removes a transfer or a request.
func (c *Client) Delete(ctx context.Context, key, id string) error {
	err := c.exchange(ctx, http.MethodDelete, "requests/"+id, key, nil, nil)
	if !Is(err, api.TypeGone) {
		return err
	}

	return c.exchange(ctx, http.MethodDelete, "transfers/"+id, key, nil, nil)
}

// NewRequest is what somebody asks for.
type NewRequest struct {
	Title     string
	Keep      time.Duration
	Bytes     int64
	Transfers int
}

// Request makes a link to give away, and one to keep that opens what was sent.
func (c *Client) Request(ctx context.Context, key string, wanted *NewRequest) (send, inbox *format.Link, err error) {
	id := format.NewID()
	send = &format.Link{Server: c.server, Kind: format.Request, ID: id, Secret: format.NewSecret()}
	inbox = &format.Link{Server: c.server, Kind: format.Inbox, ID: id, Secret: format.NewSecret()}

	outside, outsideKey, err := enter(send, "")
	if err != nil {
		return nil, nil, err
	}

	inside, insideKey, err := enter(inbox, "")
	if err != nil {
		return nil, nil, err
	}

	card, err := (&format.Card{Version: format.Version, Recipient: insideKey.Recipient().String(), Title: wanted.Title}).Seal(outsideKey.Recipient())
	if err != nil {
		return nil, nil, err //nolint:wrapcheck // it says what is wrong with the title
	}

	return send, inbox, c.exchange(ctx, http.MethodPut, "requests/"+id, key, &api.NewRequest{
		SendHash: vault.Hash(outside.Access), InboxHash: vault.Hash(inside.Access), Card: card,
		Keep: int64(wanted.Keep / time.Second), Bytes: wanted.Bytes, Transfers: wanted.Transfers,
	}, nil)
}

// enter derives what a link opens.
func enter(link *format.Link, password string) (*format.Room, *age.HybridIdentity, error) {
	room, err := link.Secret.Room(password)
	if err != nil {
		return nil, nil, err //nolint:wrapcheck // it has nothing to add
	}

	key, err := room.Key()

	return room, key, err //nolint:wrapcheck // it has nothing to add
}
