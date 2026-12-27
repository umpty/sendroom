// Package api is what the server answers to programs. docs/openapi.json describes it.
package api

import "time"

// Prefix is the start of every path.
const Prefix = "/api/v1/"

// Problem is every answer that is not a success, as in RFC 9457.
type Problem struct { //nolint:errname // it is a message first, with the name of the RFC
	Type   string `json:"type"`
	Title  string `json:"title"`
	Status int    `json:"status"`
	// Received is where an upload goes on, when it was at another place.
	Received *int64 `json:"received,omitempty"`
}

// Error is the title.
func (p *Problem) Error() string { return p.Title }

// NewSession is somebody who wants to sign in.
type NewSession struct {
	Key string `json:"key"`
}

// Account is somebody who has a key, and what the server lets him do.
type Account struct {
	Name string `json:"name"`
	// Longest is how many seconds a transfer can be kept.
	Longest int64 `json:"longest"`
	// Room is how many bytes the server can still take.
	Room int64 `json:"room"`
}

// NewTransfer announces a transfer.
type NewTransfer struct {
	Size      int64 `json:"size"`
	IndexSize int64 `json:"index_size"`
	// The hashes are SHA-256 in hexadecimal letters.
	UploadHash string `json:"upload_hash"`
	LinkHash   string `json:"link_hash,omitempty"`
	AccessHash string `json:"access_hash,omitempty"`
	// Keep is how many seconds it stays after it is complete.
	Keep int64 `json:"keep,omitempty"`
	// Downloads is how many there can be, or 0 for any number.
	Downloads int `json:"downloads,omitempty"`
}

// Transfer is what the server knows about a transfer.
type Transfer struct {
	ID        string    `json:"id"`
	Request   string    `json:"request,omitempty"`
	Size      int64     `json:"size"`
	IndexSize int64     `json:"index_size"`
	Received  int64     `json:"received"`
	Created   time.Time `json:"created"`
	// Expires is when it is deleted. Until it is complete, that is when no byte comes any more.
	Expires time.Time `json:"expires"`
	Limit   int       `json:"limit"`
	Used    int       `json:"used"`
}

// Complete tells whether everything arrived.
func (t *Transfer) Complete() bool { return t.Received == t.Size }

// Transfers is one page of a list, the oldest first.
type Transfers struct {
	Transfers []Transfer `json:"transfers"`
	// Next is where the next page starts, when there is one.
	Next string `json:"next,omitempty"`
}

// NewRequest makes a request.
type NewRequest struct {
	SendHash  string `json:"send_hash"`
	InboxHash string `json:"inbox_hash"`
	Card      []byte `json:"card"`
	Keep      int64  `json:"keep"`
	Bytes     int64  `json:"bytes"`
	Transfers int    `json:"transfers"`
}

// Request is what the server knows about a request.
type Request struct {
	ID      string    `json:"id"`
	Created time.Time `json:"created"`
	Expires time.Time `json:"expires"`
	// Keep is how many seconds each transfer stays.
	Keep      int64 `json:"keep"`
	Bytes     int64 `json:"bytes"`
	Transfers int   `json:"transfers"`
}

// Requests is one page of a list, the oldest first.
type Requests struct {
	Requests []Request `json:"requests"`
	Next     string    `json:"next,omitempty"`
}

// Invitation is what the holder of a request link gets.
type Invitation struct {
	Card    []byte    `json:"card"`
	Expires time.Time `json:"expires"`
	// Bytes and Transfers are what the request still takes.
	Bytes     int64 `json:"bytes"`
	Transfers int   `json:"transfers"`
}
