// Package disk writes files so that they are there after a crash, and asks the system what Go has no function for.
package disk

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

const (
	// Private is for files that only their owner can read.
	Private = 0o600
	// PrivateRoom is for directories that only their owner can enter.
	PrivateRoom = 0o700
	unfinished  = ".new-"
)

// ErrLocked says that another program has the lock.
var ErrLocked = errors.New("another sendroom uses this directory")

// Full tells whether an error means that the disk has no room.
func Full(err error) bool {
	return errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.EDQUOT) || noRoom(err)
}

// ReadJSON reads a file that WriteJSON wrote.
func ReadJSON(path string, into any) error {
	content, err := os.ReadFile(path) //nolint:gosec // it is in the directory of the data
	if err != nil {
		return fmt.Errorf("%w", err)
	}

	if err := json.Unmarshal(content, into); err != nil {
		return fmt.Errorf("%s is damaged, move it away to go on without it: %w", path, err)
	}

	return nil
}

// WriteJSON replaces a file in one step.
func WriteJSON(path string, value any) error {
	content, err := json.Marshal(value)
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}

	return WriteFile(path, content)
}

// Unfinished tells whether a name is that of a file whose writing was cut short.
func Unfinished(name string) bool { return strings.HasPrefix(name, unfinished) }

// WriteFile replaces a file in one step. When it returns, the disk has it.
func WriteFile(path string, content []byte) error {
	directory := filepath.Dir(path)

	file, err := os.CreateTemp(directory, unfinished)
	if err != nil {
		return fmt.Errorf("%w", err)
	}

	_, err = file.Write(content)
	if err = errors.Join(err, file.Sync(), file.Close()); err == nil {
		err = os.Rename(file.Name(), path)
	}

	if err != nil {
		return fmt.Errorf("%w", errors.Join(err, os.Remove(file.Name())))
	}

	if err := Sync(directory); err != nil {
		return fmt.Errorf("%w", err)
	}

	return nil
}
