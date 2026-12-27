package format

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
)

// Kind says what a link is for. It is the letter in its path.
type Kind string

const (
	// Transfer is a link to files.
	Transfer Kind = "t"
	// Request is a link with which somebody sends files.
	Request Kind = "r"
	// Inbox is the link that opens what was sent to a request.
	Inbox Kind = "i"
)

const (
	open   = "k"
	closed = "p"
)

// The reasons to refuse a link.
var (
	ErrLink    = errors.New("not a link of sendroom")
	ErrNoKey   = errors.New("the link is not complete: the part after # is missing or damaged")
	errVersion = errors.New("the link was made by a newer version of sendroom")
)

// Link is an address with a secret.
type Link struct {
	// Server is the address of the server, without a slash at the end.
	Server   string
	Kind     Kind
	ID       string
	Secret   Secret
	Password bool
}

// String is the whole link, with the secret.
func (l *Link) String() string {
	mark := open
	if l.Password {
		mark = closed
	}

	return l.Server + "/" + string(l.Kind) + "/" + l.ID + "#" + mark + l.Secret.Text()
}

// ParseLink reads a link. The error never holds a part of it.
func ParseLink(text string) (*Link, error) {
	address, err := url.Parse(strings.TrimSpace(text))
	if err != nil || address.Host == "" || address.User != nil || address.Scheme != "https" && address.Scheme != "http" {
		return nil, ErrLink
	}

	kind, id, found := strings.Cut(strings.Trim(address.Path, "/"), "/")
	if !found || !ValidID(strings.ToLower(id)) {
		return nil, ErrLink
	}

	link := &Link{Server: address.Scheme + "://" + strings.ToLower(address.Host), Kind: Kind(kind), ID: strings.ToLower(id)}

	switch link.Kind {
	case Transfer, Request, Inbox:
	default:
		return nil, ErrLink
	}

	err = link.open(address.Fragment)

	return link, err
}

func (l *Link) open(fragment string) error {
	if fragment == "" {
		return ErrNoKey
	}

	switch strings.ToLower(fragment[:1]) {
	case open:
	case closed:
		if l.Kind != Transfer {
			return ErrNoKey
		}

		l.Password = true
	default:
		return errVersion
	}

	secret, err := ParseSecret(fragment[1:])
	if err != nil {
		return fmt.Errorf("%w (%d of %d characters)", ErrNoKey, len(fragment), len(open)+len(Encode(l.Secret[:])))
	}

	l.Secret = secret

	return nil
}
