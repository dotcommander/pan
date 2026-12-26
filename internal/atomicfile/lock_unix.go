//go:build !windows

package atomicfile

import (
	"errors"
	"os"
	"syscall"
)

// LockExclusive acquires an exclusive advisory lock on f, retrying on EINTR.
func LockExclusive(f *os.File) error {
	return flockRetry(int(f.Fd()), syscall.LOCK_EX)
}

// Unlock releases an advisory lock on f, retrying on EINTR.
func Unlock(f *os.File) error {
	return flockRetry(int(f.Fd()), syscall.LOCK_UN)
}

func flockRetry(fd, how int) error {
	for {
		err := syscall.Flock(fd, how)
		if !errors.Is(err, syscall.EINTR) {
			return err
		}
	}
}
