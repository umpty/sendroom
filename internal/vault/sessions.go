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

// Begin remembers a session.
func (s *Sessions) Begin(token, key string) error {
	now := s.now().UTC()

	return s.change(func(open map[string]Session) { open[Hash(token)] = Session{Key: key, Created: now, Seen: now} })
}

// End forgets a session.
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

	if err := disk.WriteJSON(s.path, next); err != nil {
		return err //nolint:wrapcheck // it names the file
	}

	s.open = next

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

	return session.Key, s.apply(func(open map[string]Session) { open[hash] = session })
}

func (s *Sessions) sweep() error {
	s.mutex.Lock()
	defer s.mutex.Unlock()

	now := s.now().UTC()
	old := func(_ string, session Session) bool { return session.over(now) }

	left := maps.Clone(s.open)
	maps.DeleteFunc(left, old)

	if len(left) == len(s.open) {
		return nil
	}

	return s.apply(func(open map[string]Session) { maps.DeleteFunc(open, old) })
}
