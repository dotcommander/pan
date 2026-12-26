package atomicfile

import (
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
)

func TestWithExclusiveLockSerializesConcurrentCallers(t *testing.T) {
	t.Parallel()
	lockPath := filepath.Join(t.TempDir(), "state.lock")
	const workers = 8
	var active atomic.Int32
	var overlap atomic.Bool
	count := 0

	var wg sync.WaitGroup
	wg.Add(workers)
	for range workers {
		go func() {
			defer wg.Done()
			err := WithExclusiveLock(lockPath, 0o600, func() error {
				if active.Add(1) != 1 {
					overlap.Store(true)
				}
				count++
				active.Add(-1)
				return nil
			})
			if err != nil {
				t.Errorf("WithExclusiveLock() error = %v", err)
			}
		}()
	}
	wg.Wait()
	if overlap.Load() {
		t.Fatal("concurrent callers entered lock section together")
	}
	if count != workers {
		t.Fatalf("count = %d, want %d", count, workers)
	}
}

func TestWithExclusiveLockRejectsNilCallback(t *testing.T) {
	t.Parallel()
	lockPath := filepath.Join(t.TempDir(), "nil.lock")
	if err := WithExclusiveLock(lockPath, 0o600, nil); err == nil {
		t.Fatal("expected error for nil callback")
	}
}
