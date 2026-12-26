//go:build windows

package atomicfile

import (
	"os"

	"golang.org/x/sys/windows"
)

// LockExclusive acquires an exclusive advisory lock on f.
func LockExclusive(f *os.File) error {
	return windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK, 0, 1, 0, &windows.Overlapped{})
}

// Unlock releases an advisory lock on f.
func Unlock(f *os.File) error {
	return windows.UnlockFileEx(windows.Handle(f.Fd()), 0, 1, 0, &windows.Overlapped{})
}
