package disk_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"

	"github.com/umpty/sendroom/internal/assert"
	"github.com/umpty/sendroom/internal/disk"
)

func TestFilesAreReplacedInOneStep(t *testing.T) {
	t.Parallel()

	directory := t.TempDir()
	path := filepath.Join(directory, "state.json")

	for _, value := range []string{"first", "second"} {
		assert.OK(t, disk.WriteJSON(path, value))

		var read string
		assert.OK(t, disk.ReadJSON(path, &read))
		assert.Equal(t, "content", read, value)
	}

	entries := assert.Must(os.ReadDir(directory))(t)
	assert.Equal(t, "nothing is left over", len(entries), 1)

	if runtime.GOOS != "windows" {
		assert.Equal(t, "rights", assert.Must(os.Stat(path))(t).Mode().Perm(), 0o600)
	}
}

func TestSaysWhatIsWrongWithAFile(t *testing.T) {
	t.Parallel()

	directory := t.TempDir()
	path := filepath.Join(directory, "state.json")

	var value string

	assert.Is(t, "missing", disk.ReadJSON(path, &value), os.ErrNotExist)
	assert.OK(t, os.WriteFile(path, []byte("{"), 0o600))
	assert.Contains(t, disk.ReadJSON(path, &value).Error(), path, "damaged")
	assert.True(t, "no JSON", disk.WriteJSON(path, func() {}) != nil)
	assert.True(t, "no directory", disk.WriteFile(filepath.Join(directory, "x", "y"), nil) != nil)

	// A directory with something in it cannot be replaced by a file.
	assert.OK(t, os.MkdirAll(filepath.Join(directory, "taken", "x"), 0o700))
	assert.True(t, "a directory", disk.WriteFile(filepath.Join(directory, "taken"), nil) != nil)
	assert.Equal(t, "nothing is left over", len(assert.Must(os.ReadDir(directory))(t)), 2)
}

func TestALockHasOneOwner(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "lock")
	first := assert.Must(disk.Lock(path, false))(t)

	_, err := disk.Lock(path, false)
	assert.Is(t, "second", err, disk.ErrLocked)

	taken := make(chan error, 1)

	go func() {
		second, problem := disk.Lock(path, true)
		if problem == nil {
			problem = second.Close()
		}

		taken <- problem
	}()

	assert.OK(t, first.Close())
	assert.OK(t, <-taken)

	_, err = disk.Lock(filepath.Join(path, "x"), false)
	assert.True(t, "no directory", err != nil)
}

func TestKnowsTheRoomOnADisk(t *testing.T) {
	t.Parallel()

	assert.True(t, "there is room", assert.Must(disk.Free(t.TempDir()))(t) > 0)

	_, err := disk.Free(filepath.Join(t.TempDir(), "missing"))
	assert.True(t, "missing", err != nil)

	assert.True(t, "full", disk.Full(fmt.Errorf("write: %w", syscall.ENOSPC)))
	assert.True(t, "something else", !disk.Full(errors.ErrUnsupported))
}
