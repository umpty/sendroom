//go:build windows

package disk

import (
	"errors"
	"fmt"
	"os"

	"golang.org/x/sys/windows"
)

// Free is how many bytes the user can still write.
func Free(directory string) (int64, error) {
	name, err := windows.UTF16PtrFromString(directory)
	if err != nil {
		return 0, err //nolint:wrapcheck // the caller says what it was for
	}

	var available uint64
	if err := windows.GetDiskFreeSpaceEx(name, &available, nil, nil); err != nil {
		return 0, err //nolint:wrapcheck // the caller says what it was for
	}

	return int64(available), nil
}

// Lock takes a file until it is closed or the program ends.
func Lock(path string, wait bool) (*os.File, error) { //nolint:revive // two ways to lock, nothing else
	file, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, Private) //nolint:gosec // it is in the directory of the data
	if err != nil {
		return nil, fmt.Errorf("lock: %w", err)
	}

	how := uint32(windows.LOCKFILE_EXCLUSIVE_LOCK)
	if !wait {
		how |= windows.LOCKFILE_FAIL_IMMEDIATELY
	}

	err = windows.LockFileEx(windows.Handle(file.Fd()), how, 0, 1, 0, &windows.Overlapped{})
	if errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
		err = ErrLocked
	}

	if err != nil {
		return nil, errors.Join(fmt.Errorf("lock: %w", err), file.Close())
	}

	return file, nil
}

// Sync does nothing: Windows has no such call, and NTFS keeps a journal of names.
func Sync(string) error { return nil }

func noRoom(err error) bool {
	return errors.Is(err, windows.ERROR_DISK_FULL) || errors.Is(err, windows.ERROR_HANDLE_DISK_FULL)
}
