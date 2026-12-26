package atomicfile

import (
	"errors"
	"fmt"
	"os"
)

// WithExclusiveLock opens or creates lockPath, holds an exclusive OS lock
// across fn, and releases the lock and descriptor before returning.
func WithExclusiveLock(lockPath string, perm os.FileMode, fn func() error) error {
	if fn == nil {
		return errors.New("nil lock callback")
	}
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, perm)
	if err != nil {
		return fmt.Errorf("open lock file: %w", err)
	}
	defer func() { _ = f.Close() }()
	if err := LockExclusive(f); err != nil {
		return fmt.Errorf("acquire file lock: %w", err)
	}
	defer func() { _ = Unlock(f) }()
	return fn()
}
