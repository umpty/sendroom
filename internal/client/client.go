// Package client sends files to a server and gets them back. Everything secret stays on this side.
package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/umpty/sendroom/internal/api"
)

const (
	dialTime   = 15 * time.Second
	answerTime = 60 * time.Second
	keepAlive  = 15 * time.Second
	firstPause = 500 * time.Millisecond
	mostPause  = 30 * time.Second
	largest    = 16 << 20
	frameBytes = 16 << 10

	// Patience is how long a transfer goes on trying while nothing gets through.
	Patience = 15 * time.Minute
)

// The reasons to stop that are no answer of a server.
var (
	ErrServer   = errors.New("needs the address of a server, such as https://send.example.org")
	ErrInsecure = errors.New("this address has no HTTPS, so others can read who you are. Set SENDROOM_INSECURE_HTTP=true to accept that")
	errAnswer   = errors.New("this is no answer of a sendroom server")
	ErrStalled  = errors.New("nothing gets through any more")
)

// Client talks to one server.
type Client struct {
	server string
	http   *http.Client
	// Retry is told why something is tried again, and how long that takes.
	retry    func(error, time.Duration)
	patience time.Duration
}

// Options change how a client works.
type Options struct {
	// Insecure accepts addresses without HTTPS.
	Insecure bool
	Retry    func(error, time.Duration)
	Patience time.Duration
}

// New makes a client. The address has no path.
func New(server string, options *Options) (*Client, error) {
	address, err := CheckServer(server)
	if err != nil {
		return nil, err
	}

	if address.Scheme != "https" && !local(address.Hostname()) && !options.Insecure {
		return nil, ErrInsecure
	}

	retry := options.Retry
	if retry == nil {
		retry = func(error, time.Duration) {}
	}

	return &Client{
		server: address.String(),
		retry:  retry, patience: options.Patience,
		http: &http.Client{
			// A proof belongs to one server. It never follows it to another one.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
			Transport: &http.Transport{
				Proxy:                 http.ProxyFromEnvironment,
				DialContext:           (&net.Dialer{Timeout: dialTime, KeepAlive: keepAlive}).DialContext,
				TLSHandshakeTimeout:   dialTime,
				ResponseHeaderTimeout: answerTime,
				IdleConnTimeout:       answerTime,
				ForceAttemptHTTP2:     true,
				DisableCompression:    true,
			},
		},
	}, nil
}

// CheckServer reads the address of a server.
func CheckServer(text string) (*url.URL, error) {
	address, err := url.Parse(strings.TrimSuffix(strings.TrimSpace(text), "/"))
	if err != nil || address.Hostname() == "" || address.Scheme != "https" && address.Scheme != "http" {
		return nil, ErrServer
	}

	plain := &url.URL{Scheme: address.Scheme, Host: address.Host}
	if plain.String() != address.String() {
		return nil, ErrServer
	}

	return plain, nil
}

func local(host string) bool {
	address := net.ParseIP(host)

	return strings.EqualFold(host, "localhost") || address != nil && address.IsLoopback()
}

// Server is the address without a slash at the end.
func (c *Client) Server() string { return c.server }

// call is one question to the server.
type call struct {
	method, path, proof string

	header http.Header
	body   []byte
	// moving is told how many bytes of the body left.
	moving func(done int)
}

// watched is a body that says how far it is. The transport may read on after it gave an answer, when it has given up on
// a connection, but the bytes and who is told belong to somebody else by then.
//
// It gives little at a time, because HTTP/2 makes one frame of what it gets, and whoever is on the other side sees
// nothing of a frame before all of it arrived. On a slow line that takes longer than a proxy waits.
type watched struct {
	mutex  sync.Mutex
	rest   *bytes.Reader
	moving func(done int)
}

func (w *watched) Read(into []byte) (int, error) {
	w.mutex.Lock()
	defer w.mutex.Unlock()

	if w.rest == nil {
		return 0, http.ErrBodyReadAfterClose
	}

	count, err := w.rest.Read(into[:min(len(into), frameBytes)])
	w.moving(int(w.rest.Size()) - w.rest.Len())

	return count, err //nolint:wrapcheck // io.EOF has to stay what it is
}

func (w *watched) Close() error {
	w.mutex.Lock()
	defer w.mutex.Unlock()

	w.rest = nil

	return nil
}

// ask sends a question once and returns the answer when it is a success.
func (c *Client) ask(ctx context.Context, one *call) (*http.Response, error) {
	request, err := http.NewRequestWithContext(ctx, one.method, c.server+api.Prefix+one.path, bytes.NewReader(one.body))
	if err != nil {
		return nil, fmt.Errorf("request: %w", err)
	}

	if one.moving != nil {
		body := &watched{rest: bytes.NewReader(one.body), moving: one.moving}
		defer body.Close() //nolint:errcheck // it has nothing to say

		request.Body, request.GetBody = body, nil
	}

	maps.Copy(request.Header, one.header)

	if one.proof != "" {
		request.Header.Set("Authorization", "Bearer "+one.proof)
	}

	response, err := c.http.Do(request)
	if err != nil {
		return nil, &connectionError{err}
	}

	if response.StatusCode/100 == 2 { //nolint:mnd // all of 200
		return response, nil
	}

	return nil, errors.Join(refusal(response), response.Body.Close())
}

// connectionError is what may be over in a moment.
type connectionError struct{ err error }

// Error leaves out the address, because it can be long and says nothing new.
func (c *connectionError) Error() string {
	if inner, ok := errors.AsType[*url.Error](c.err); ok {
		return inner.Err.Error()
	}

	return c.err.Error()
}

func (c *connectionError) Unwrap() error { return c.err }

// answerError is a refusal that is not from a sendroom server, but from something in front of it.
type answerError struct{ status int }

func (a *answerError) Error() string {
	return fmt.Sprintf("%v: %d %s", errAnswer, a.status, http.StatusText(a.status))
}

// retryError says when to ask again.
type retryError struct {
	error

	after time.Duration
}

func (r *retryError) Unwrap() error { return r.error }

func refusal(response *http.Response) error {
	text, err := io.ReadAll(io.LimitReader(response.Body, largest))
	if err != nil {
		return &connectionError{err}
	}

	var problem api.Problem

	refused := error(&answerError{response.StatusCode})
	if json.Unmarshal(text, &problem) == nil && problem.Status == response.StatusCode && problem.Type != "" {
		refused = &problem
	}

	switch response.StatusCode {
	case http.StatusTooManyRequests, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout, http.StatusRequestTimeout:
	default:
		return refused
	}

	if problem.Type == api.TypeGuesses {
		return refused
	}

	seconds, err := strconv.Atoi(response.Header.Get("Retry-After"))
	if err != nil {
		seconds = 0
	}

	return &retryError{refused, time.Duration(min(max(seconds, 0), int(mostPause/time.Second))) * time.Second}
}

// Is tells whether an error is a certain answer of the server.
func Is(err error, kind string) bool {
	problem, ok := errors.AsType[*api.Problem](err)

	return ok && problem.Type == kind
}

// passing tells whether something may work in a moment.
func passing(err error) bool {
	_, connection := errors.AsType[*connectionError](err)
	_, later := errors.AsType[*retryError](err)

	return connection || later
}

// insist tries something again as long as the connection is the problem. Progress starts the patience anew.
func (c *Client) insist(ctx context.Context, try func() (progress bool, err error)) error {
	last, pause := time.Now(), firstPause

	for {
		progress, err := try()
		if err == nil {
			return nil
		}

		if ctx.Err() != nil {
			return context.Cause(ctx) //nolint:wrapcheck // the reason why somebody stopped it
		}

		if !passing(err) {
			return err
		}

		if progress {
			last, pause = time.Now(), firstPause
		}

		wait := pause
		if later, ok := errors.AsType[*retryError](err); ok {
			wait = max(wait, later.after)
		}

		if time.Since(last)+wait > c.patience {
			return fmt.Errorf("%w: %w", ErrStalled, err)
		}

		// Many that were cut at the same moment do not come back at the same moment.
		wait += rand.N(wait/4 + 1) //nolint:gosec // it is no secret
		c.retry(err, wait)

		select {
		case <-time.After(wait):
		case <-ctx.Done():
		}

		pause = min(pause*2, mostPause) //nolint:mnd // twice as long each time
	}
}

// exchange sends JSON and reads JSON. Every such call can be made twice without harm.
func (c *Client) exchange(ctx context.Context, method, path, proof string, send, receive any) error {
	one := &call{method: method, path: path, proof: proof}

	if send != nil {
		body, err := json.Marshal(send)
		if err != nil {
			return fmt.Errorf("request: %w", err)
		}

		one.body, one.header = body, http.Header{"Content-Type": {"application/json"}}
	}

	return c.insist(ctx, func() (bool, error) {
		limited, cancel := context.WithTimeout(ctx, answerTime)
		defer cancel()

		response, err := c.ask(limited, one)
		if err != nil {
			return false, err
		}

		return false, understand(response, receive)
	})
}

func understand(response *http.Response, into any) error {
	text, err := io.ReadAll(io.LimitReader(response.Body, largest))
	if err = errors.Join(err, response.Body.Close()); err != nil {
		return &connectionError{err}
	}

	if into == nil {
		return nil
	}

	if err := json.Unmarshal(text, into); err != nil {
		return errAnswer
	}

	return nil
}
