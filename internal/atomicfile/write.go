// Package atomicfile writes complete files without exposing partial output.
package atomicfile

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// Write replaces path atomically. It preserves an existing file's mode and
// uses mode for a new file.
func Write(path string, data []byte, mode os.FileMode) error {
	return WriteWithOptions(path, data, mode, Options{ParentMode: 0o750})
}

// Options controls how a replacement treats the parent and an existing destination.
type Options struct {
	// ParentMode is the mode for newly created directories. Zero requires an existing parent.
	ParentMode os.FileMode
	// ExactMode applies the requested permissions even when replacing an existing file.
	ExactMode bool
}

// WriteWithOptions atomically replaces path using the requested publication policy.
func WriteWithOptions(path string, data []byte, mode os.FileMode, options Options) error {
	return streamFileWith(path, mode, replaceFile, func(w io.Writer) error {
		_, err := w.Write(data)
		return err
	}, defaultOps(options))
}

// WriteNew publishes path only when it does not already exist. It avoids the
// check-then-replace race by linking the completed temporary file into place.
func WriteNew(path string, data []byte, mode os.FileMode) error {
	return StreamNew(path, mode, func(w io.Writer) error {
		_, err := w.Write(data)
		return err
	})
}

// StreamNew streams a complete file into private staging and publishes exclusively.
func StreamNew(path string, mode os.FileMode, write func(io.Writer) error) error {
	return streamFile(path, mode, publishNew, write)
}

// PublishedError means the complete destination exists, but durability failed.
// Callers must retain it and must not treat it as an unpublished temporary file.
type PublishedError struct{ Err error }

func (e *PublishedError) Error() string { return "output published: " + e.Err.Error() }
func (e *PublishedError) Unwrap() error { return e.Err }

type stagedFile interface {
	io.Writer
	Name() string
	Chmod(os.FileMode) error
	Sync() error
	Close() error
}
type fileOps struct {
	create  func(string, string) (stagedFile, error)
	syncDir func(string) error
	options Options
}

func streamFile(path string, mode os.FileMode, publish func(string, string) error, write func(io.Writer) error) error {
	return streamFileWith(path, mode, publish, write, defaultOps(Options{ParentMode: 0o750}))
}

func defaultOps(options Options) fileOps {
	return fileOps{
		options: options,
		create:  func(dir, pattern string) (stagedFile, error) { return os.CreateTemp(dir, pattern) },
		syncDir: syncDir,
	}
}

func streamFileWith(path string, mode os.FileMode, publish func(string, string) error, write func(io.Writer) error, ops fileOps) error {
	effectiveMode, err := outputMode(path, mode)
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if ops.options.ExactMode {
		effectiveMode = mode
	}
	if ops.options.ParentMode != 0 {
		if mkdirErr := os.MkdirAll(dir, ops.options.ParentMode); mkdirErr != nil {
			return fmt.Errorf("create output directory: %w", mkdirErr)
		}
	}
	tmp, err := ops.create(dir, ".pan-*.tmp")
	if err != nil {
		return fmt.Errorf("create temporary output: %w", err)
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()

	if err := write(tmp); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temporary output: %w", err)
	}
	if err := tmp.Chmod(effectiveMode); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("set temporary output mode: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync temporary output: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temporary output: %w", err)
	}
	if err := publish(tmpName, path); err != nil {
		return fmt.Errorf("publish output: %w", err)
	}
	if err := ops.syncDir(dir); err != nil {
		return &PublishedError{Err: err}
	}
	return nil
}

func outputMode(path string, mode os.FileMode) (os.FileMode, error) {
	info, err := os.Lstat(path)
	if err == nil {
		if !info.Mode().IsRegular() {
			return 0, errors.New("output path is not a regular file")
		}
		return info.Mode().Perm(), nil
	}
	if !os.IsNotExist(err) {
		return 0, fmt.Errorf("stat output: %w", err)
	}
	return mode, nil
}
