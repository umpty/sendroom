package vault

import (
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/umpty/sendroom/internal/disk"
)

const (
	// KeyPrefix is how every key begins, so that it is recognized when it turns up where it should not be.
	KeyPrefix = "sendroom_"
	keyFile   = "keys.json"
	keyLock   = "keys.lock"
	idLength  = 12
)

// The reasons to refuse a key or its name.
var (
	ErrKeyName  = errors.New("a name has 1 to 40 letters, digits, dots, dashes or underscores")
	ErrKeyTaken = errors.New("there is a key with this name")
	ErrKeyGone  = errors.New("there is no key with this name")
)

// Key is the right to send files and to ask for them.
type Key struct {
	ID      string    `json:"id"`
	Name    string    `json:"name"`
	Hash    string    `json:"hash"`
	Created time.Time `json:"created"`
}

// Keys is the file with the keys. The commands change it while the server runs, so it is read again when it changed.
type Keys struct {
	directory string
	now       func() time.Time

	mutex sync.Mutex
	info  os.FileInfo
	keys  []Key
}

// OpenKeys reads the keys of a directory.
func OpenKeys(directory string, now func() time.Time) (*Keys, error) {
	keys := &Keys{directory: directory, now: now}
	_, err := keys.List()

	return keys, err
}

// List returns the keys in the order they were made.
func (k *Keys) List() ([]Key, error) {
	k.mutex.Lock()
	defer k.mutex.Unlock()

	path := filepath.Join(k.directory, keyFile)

	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		k.info, k.keys = nil, nil

		return nil, nil
	}

	if err != nil {
		return nil, fmt.Errorf("keys: %w", err)
	}

	// Every change makes a new file.
	if k.info != nil && os.SameFile(info, k.info) && info.ModTime().Equal(k.info.ModTime()) && info.Size() == k.info.Size() {
		return slices.Clone(k.keys), nil
	}

	var keys []Key
	if err := disk.ReadJSON(path, &keys); err != nil {
		return nil, err //nolint:wrapcheck // it names the file
	}

	k.info, k.keys = info, keys

	return slices.Clone(keys), nil
}

// Add makes a key and returns its text, which is not kept.
func (k *Keys) Add(name string) (string, error) {
	if !regexp.MustCompile(`^[A-Za-z0-9._-]{1,40}$`).MatchString(name) {
		return "", ErrKeyName
	}

	text := KeyPrefix + strings.ToLower(rand.Text())

	return text, k.change(func(keys []Key) ([]Key, error) {
		if slices.ContainsFunc(keys, func(one Key) bool { return one.Name == name }) {
			return nil, ErrKeyTaken
		}

		return append(keys, Key{ID: strings.ToLower(rand.Text()[:idLength]), Name: name, Hash: Hash(text), Created: k.now().UTC()}), nil
	})
}

// Remove takes a key away. Its requests take nothing any more. What was sent stays until it expires.
func (k *Keys) Remove(name string) error {
	return k.change(func(keys []Key) ([]Key, error) {
		left := slices.DeleteFunc(slices.Clone(keys), func(one Key) bool { return one.Name == name })
		if len(left) == len(keys) {
			return nil, ErrKeyGone
		}

		return left, nil
	})
}

func (k *Keys) change(with func([]Key) ([]Key, error)) error {
	if err := os.MkdirAll(k.directory, disk.PrivateRoom); err != nil {
		return fmt.Errorf("keys: %w", err)
	}

	lock, err := disk.Lock(filepath.Join(k.directory, keyLock), true)
	if err != nil {
		return err //nolint:wrapcheck // it names the file
	}

	keys, err := k.List()
	if err == nil {
		keys, err = with(keys)
	}

	if err == nil {
		err = disk.WriteJSON(filepath.Join(k.directory, keyFile), keys)
	}

	return errors.Join(err, lock.Close())
}

// Find returns the key with a text.
func (k *Keys) Find(text string) (Key, error) {
	return k.first(func(one *Key) bool { return matches(text, one.Hash) })
}

// ByID returns a key that is still there.
func (k *Keys) ByID(id string) (Key, error) {
	return k.first(func(one *Key) bool { return one.ID == id })
}

func (k *Keys) first(wanted func(*Key) bool) (Key, error) {
	keys, err := k.List()
	if err != nil {
		return Key{}, err
	}

	for index := range keys {
		if wanted(&keys[index]) {
			return keys[index], nil
		}
	}

	return Key{}, ErrDenied
}
