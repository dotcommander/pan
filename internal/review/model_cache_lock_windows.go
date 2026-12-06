//go:build windows

package review

import "errors"

func withModelCacheLock(_ string, fn func() error) error {
	if fn == nil {
		return errors.New("nil lock callback")
	}
	return fn()
}
