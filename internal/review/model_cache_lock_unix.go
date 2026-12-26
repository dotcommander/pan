//go:build !windows

package review

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

func withModelCacheLock(lockPath string, fn func() error) error {
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return fmt.Errorf("open model cache lock: %w", err)
	}
	defer func() { _ = f.Close() }()
	if err := flockRetry(int(f.Fd()), syscall.LOCK_EX); err != nil {
		return fmt.Errorf("lock model cache: %w", err)
	}
	defer func() { _ = flockRetry(int(f.Fd()), syscall.LOCK_UN) }()
	return fn()
}

func flockRetry(fd, how int) error {
	for {
		err := syscall.Flock(fd, how)
		if !errors.Is(err, syscall.EINTR) {
			return err
		}
	}
}
