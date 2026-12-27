// Package door limits how many connections are open, so that nobody who says little can hold all of them.
package door

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"sync"
	"time"
)

const (
	// youth is the age that a connection gets at most when it asks for something. Whoever only asks for things that are
	// open to all stays older than somebody who just came.
	youth = 500 * time.Millisecond
	look  = 50 * time.Millisecond
)

type contextKey struct{}

// Listener accepts connections, and only so many at once.
type Listener struct {
	net.Listener

	limit int

	mutex  sync.Mutex
	open   map[*connection]*place
	peers  map[netip.Addr]*peer
	left   chan struct{}
	closed chan struct{}
	once   sync.Once
}

type place struct {
	// since is when the connection came or when its latest claim ended. It is zero while it is claimed.
	since time.Time
	peer  *peer
}

// peer is the other end of connections: a visitor, or a proxy with everybody behind it.
type peer struct {
	open, unclaimed int
}

// Listen wraps a listener. Beyond the limit a new connection takes the place of one that nobody has claimed, of the peer
// that has the most of them, the oldest. Otherwise somebody could hold every place, by saying nothing or by asking for
// things that are open to all.
func Listen(inner net.Listener, limit int) *Listener {
	return &Listener{
		Listener: inner, limit: limit, open: map[*connection]*place{}, peers: map[netip.Addr]*peer{}, left: make(chan struct{}, 1), closed: make(chan struct{}),
	}
}

// Accept waits for a connection and makes room for it.
func (l *Listener) Accept() (net.Conn, error) {
	inner, err := l.Listener.Accept()
	if err != nil {
		return nil, err //nolint:wrapcheck // the HTTP server compares it and looks for Temporary
	}

	conn := &connection{Conn: inner, listener: l}

	for !l.enter(conn) {
		select {
		case <-l.left:
		case <-time.After(look):
		case <-l.closed:
			return nil, errors.Join(net.ErrClosed, inner.Close())
		}
	}

	return conn, nil
}

func (l *Listener) enter(conn *connection) bool {
	l.mutex.Lock()
	defer l.mutex.Unlock()

	if len(l.open) >= l.limit {
		stranger := l.stranger()
		if stranger == nil || !l.end(stranger) {
			return false
		}
	}

	address := peerOf(conn)

	from, known := l.peers[address]
	if !known {
		from = &peer{}
		l.peers[address] = from
	}

	from.open++
	from.unclaimed++
	l.open[conn] = &place{since: time.Now(), peer: from}

	return true
}

// peerOf returns the address of the other end, and with IPv6 the network, because one visitor has all of it.
func peerOf(conn net.Conn) netip.Addr {
	const networkBits = 64

	remote, ok := conn.RemoteAddr().(*net.TCPAddr)
	if !ok {
		return netip.Addr{}
	}

	address := remote.AddrPort().Addr().WithZone("").Unmap()
	if network, err := address.Prefix(networkBits); address.Is6() && err == nil {
		return network.Addr()
	}

	return address
}

// stranger finds the connection that goes for a new one.
func (l *Listener) stranger() *connection {
	var (
		found *connection
		best  *place
	)

	for conn, one := range l.open {
		if one.since.IsZero() {
			continue
		}

		if best == nil || one.peer.unclaimed > best.peer.unclaimed || one.peer.unclaimed == best.peer.unclaimed && one.since.Before(best.since) {
			found, best = conn, one
		}
	}

	return found
}

// end closes a connection to make room. The caller holds the lock.
func (l *Listener) end(conn *connection) bool {
	l.remove(conn)

	err := conn.Conn.Close()

	return err == nil || errors.Is(err, net.ErrClosed)
}

func (l *Listener) remove(conn *connection) {
	one, found := l.open[conn]
	if !found {
		return
	}

	delete(l.open, conn)

	one.peer.open--
	if !one.since.IsZero() {
		one.peer.unclaimed--
	}

	if one.peer.open == 0 {
		delete(l.peers, peerOf(conn))
	}
}

// mark notes when the claim of a connection ended, or that somebody claimed it when the time is zero.
func (l *Listener) mark(conn *connection, since time.Time) {
	l.mutex.Lock()
	defer l.mutex.Unlock()

	one, found := l.open[conn]
	if !found || since.IsZero() == one.since.IsZero() {
		return
	}

	if one.since = since; since.IsZero() {
		one.peer.unclaimed--
	} else {
		one.peer.unclaimed++
	}

	l.wake()
}

// asks notes the start of a request. A connection that was open for long would be the first to go otherwise.
func (l *Listener) asks(conn *connection) {
	l.mutex.Lock()
	defer l.mutex.Unlock()

	youngest := time.Now().Add(-youth)
	if one, found := l.open[conn]; found && !one.since.IsZero() && one.since.Before(youngest) {
		one.since = youngest
	}
}

func (l *Listener) leave(conn *connection) {
	l.mutex.Lock()
	defer l.mutex.Unlock()

	l.remove(conn)
	l.wake()
}

func (l *Listener) wake() {
	select {
	case l.left <- struct{}{}:
	default:
	}
}

// Close stops accepting.
func (l *Listener) Close() error {
	l.once.Do(func() { close(l.closed) })

	return l.Listener.Close() //nolint:wrapcheck // passed through unchanged
}

type connection struct {
	net.Conn

	listener *Listener
}

func (c *connection) Close() error {
	defer c.listener.leave(c)

	return c.Conn.Close() //nolint:wrapcheck // passed through unchanged
}

// Context puts the connection of a listener of this package into the context of its requests.
// It is meant for the field ConnContext of an http.Server.
func Context(ctx context.Context, conn net.Conn) context.Context {
	return context.WithValue(ctx, contextKey{}, conn)
}

// State notes when a connection waits for its next request. It is meant for the field ConnState of an http.Server.
// The end of a handler would be too early, because the answer is not sent then.
func State(conn net.Conn, state http.ConnState) {
	if kept, ok := conn.(*connection); ok && state == http.StateIdle {
		kept.listener.mark(kept, time.Now())
	}
}

// Claim keeps the connection of a request open until its answer is sent. It is for whoever is known, or got a share.
func Claim(ctx context.Context) { markContext(ctx, time.Time{}) }

// Unclaim ends a claim early, because the request turned out to deserve none.
func Unclaim(ctx context.Context) { markContext(ctx, time.Now()) }

// Asks notes the start of a request.
func Asks(ctx context.Context) {
	if conn, ok := ctx.Value(contextKey{}).(*connection); ok {
		conn.listener.asks(conn)
	}
}

func markContext(ctx context.Context, since time.Time) {
	if conn, ok := ctx.Value(contextKey{}).(*connection); ok {
		conn.listener.mark(conn, since)
	}
}
