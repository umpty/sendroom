//go:build unix

package disk

import (
	"errors"
	"fmt"
	"os"

	"golang.org/x/sys/unix"
)

// Free is how many bytes the user can still write.
func Free(directory string) (int64, error) {
	var status unix.Statfs_t
	if err := unix.Statfs(directory, &status); err != nil {
		return 0, err //nolint:wrapcheck // the caller says what it was for
	}

	return product(status.Bavail, status.Bsize), nil
}

// product hides that the types of these fields differ between systems.
func product[Blocks, Size int32 | int64 | uint32 | uint64](blocks Blocks, size Size) int64 {
	return int64(blocks) * int64(size)
}

// Lock takes a file until it is closed or the program ends.
func Lock(path string, wait bool) (*os.File, error) { //nolint:revive // two ways to lock, nothing else
	file, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, Private) //nolint:gosec // it is in the directory of the data
	if err != nil {
		return nil, fmt.Errorf("lock: %w", err)
	}

	how := unix.LOCK_EX
	if !wait {
		how |= unix.LOCK_NB
	}

	for {
		err = unix.Flock(int(file.Fd()), how)
		if !errors.Is(err, unix.EINTR) {
			break
		}
	}

	if errors.Is(err, unix.EWOULDBLOCK) {
		err = ErrLocked
	}

	if err != nil {
		return nil, errors.Join(fmt.Errorf("lock: %w", err), file.Close())
	}

	return file, nil
}

// Sync makes a new name last.
func Sync(path string) error {
	directory, err := os.Open(path) //nolint:gosec // it is in the directory of the data
	if err != nil {
		return err //nolint:wrapcheck // the caller says what it was for
	}

	return errors.Join(directory.Sync(), directory.Close())
}

func noRoom(error) bool { return false }
