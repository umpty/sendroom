package vault

import (
	"errors"
	"maps"
	"os"
	"sync"
	"time"

	"github.com/umpty/sendroom/internal/disk"
)

const (
	// SessionLife is how long a session lasts at most.
	SessionLife = 90 * 24 * time.Hour
	// SessionIdle is how long it lasts without a visit.
	SessionIdle = 14 * 24 * time.Hour
	noteEvery   = time.Hour
)

// Session is somebody who signed in with a key.
type Session struct {
	Key     string    `json:"key"`
	Created time.Time `json:"created"`
	Seen    time.Time `json:"seen"`
}

// Sessions are all of them, by the hash of what the browser holds.
type Sessions struct {
	path string
	now  func() time.Time

	mutex sync.Mutex
	open  map[string]Session
	// behind is set when the disk does not have all of it.
	behind bool
}

func openSessions(path string, now func() time.Time) (*Sessions, error) {
	sessions := &Sessions{path: path, now: now, open: map[string]Session{}}

	if err := disk.ReadJSON(path, &sessions.open); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err //nolint:wrapcheck // it names the file
	}

	return sessions, nil
}

func (s *Session) over(now time.Time) bool {
	return now.Sub(s.Created) >= SessionLife || now.Sub(s.Seen) >= SessionIdle
}

// Begin remembers a session. It counts even when there is an error, which says that the disk does not have it.
func (s *Sessions) Begin(token, key string) error {
	now := s.now().UTC()

	return s.change(func(open map[string]Session) { open[Hash(token)] = Session{Key: key, Created: now, Seen: now} })
}

// End forgets a session, as Begin remembers one.
func (s *Sessions) End(token string) error {
	return s.change(func(open map[string]Session) { delete(open, Hash(token)) })
}

func (s *Sessions) change(with func(map[string]Session)) error {
	s.mutex.Lock()
	defer s.mutex.Unlock()

	return s.apply(with)
}

func (s *Sessions) apply(with func(map[string]Session)) error {
	next := maps.Clone(s.open)
	with(next)

	// Whoever wants to make room on a full disk has to sign in first. So what cannot be written only counts until a
	// restart, and the next sweep tries again.
	s.open, s.behind = next, true

	if err := disk.WriteJSON(s.path, next); err != nil {
		return err //nolint:wrapcheck // it names the file
	}

	s.behind = false

	return nil
}

// Find returns the key of a session.
func (s *Sessions) Find(token string) (string, error) {
	s.mutex.Lock()
	defer s.mutex.Unlock()

	hash, now := Hash(token), s.now().UTC()

	session, found := s.open[hash]
	if !found || session.over(now) {
		return "", ErrDenied
	}

	if now.Sub(session.Seen) < noteEvery {
		return session.Key, nil
	}

	session.Seen = now

	if s.apply(func(open map[string]Session) { open[hash] = session }) != nil {
		// It counts all the same. The sweep says what is wrong with the disk.
		return session.Key, nil
	}

	return session.Key, nil
}

func (s *Sessions) sweep() error {
	s.mutex.Lock()
	defer s.mutex.Unlock()

	now := s.now().UTC()
	old := func(_ string, session Session) bool { return session.over(now) }

	left := maps.Clone(s.open)
	maps.DeleteFunc(left, old)

	if len(left) == len(s.open) && !s.behind {
		return nil
	}

	return s.apply(func(open map[string]Session) { maps.DeleteFunc(open, old) })
}
