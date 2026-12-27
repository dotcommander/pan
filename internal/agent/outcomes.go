package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"

	"github.com/dotcommander/pan/internal/eval"
)

const maxOutcomeRecordBytes = 1 << 20

type outcomeLedger struct {
	mu         sync.Mutex
	parent     string
	name       string
	parentInfo fs.FileInfo
	targetInfo fs.FileInfo
}

// OpenOutcomeLedger binds an outcome ledger parent directory via os.OpenRoot,
// creates missing files exclusively with mode 0600, and rejects symlinks,
// non-regular files, or group/other-accessible permissions.
func OpenOutcomeLedger(path string) (OutcomeWriter, error) {
	ledger, err := newOutcomeLedger(path)
	if err != nil {
		return nil, err
	}
	return ledger.write, nil
}

// AppendOutcome writes one privacy-minimal eval ledger record through a
// descriptor-verified os.Root writer bound on first call.
func AppendOutcome(path string) OutcomeWriter {
	var (
		mu     sync.Mutex
		ledger *outcomeLedger
	)
	return func(ctx context.Context, record eval.OutcomeRecord) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		mu.Lock()
		if ledger == nil {
			bound, err := newOutcomeLedger(path)
			if err != nil {
				mu.Unlock()
				return err
			}
			ledger = bound
		}
		current := ledger
		mu.Unlock()
		return current.write(ctx, record)
	}
}

func newOutcomeLedger(path string) (*outcomeLedger, error) {
	if path == "" {
		return nil, errors.New("outcome path is empty")
	}
	clean := filepath.Clean(path)
	name := filepath.Base(clean)
	if name == "." || name == "/" || name == string(filepath.Separator) {
		return nil, errors.New("outcome path has no file name")
	}
	parent := filepath.Dir(clean)
	if err := os.MkdirAll(parent, 0o700); err != nil {
		return nil, fmt.Errorf("create outcome directory: %w", err)
	}
	ledger := &outcomeLedger{parent: parent, name: name}
	if err := ledger.bind(); err != nil {
		return nil, err
	}
	return ledger, nil
}

func (l *outcomeLedger) bind() error {
	root, err := os.OpenRoot(l.parent)
	if err != nil {
		return fmt.Errorf("open outcome parent: %w", err)
	}
	defer func() { _ = root.Close() }()

	parentInfo, err := root.Stat(".")
	if err != nil || !parentInfo.IsDir() {
		return errors.New("outcome parent is not a directory")
	}
	targetInfo, err := root.Lstat(l.name)
	if errors.Is(err, fs.ErrNotExist) {
		file, openErr := root.OpenFile(l.name, os.O_WRONLY|os.O_APPEND|os.O_CREATE|os.O_EXCL, 0o600)
		if openErr != nil {
			if errors.Is(openErr, fs.ErrExist) {
				return errors.New("outcome ledger was created concurrently")
			}
			return fmt.Errorf("create outcome ledger: %w", openErr)
		}
		targetInfo, err = verifyOutcomeFile(root, l.name, file, nil)
		if closeErr := file.Close(); err == nil && closeErr != nil {
			err = closeErr
		}
		if err != nil {
			return err
		}
	} else if err != nil {
		return fmt.Errorf("lstat outcome ledger: %w", err)
	} else if err := validateOutcomeTarget(targetInfo); err != nil {
		return err
	}
	l.parentInfo = parentInfo
	l.targetInfo = targetInfo
	return nil
}

func (l *outcomeLedger) write(ctx context.Context, record eval.OutcomeRecord) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	data, err := json.Marshal(record)
	if err != nil {
		return fmt.Errorf("encode outcome: %w", err)
	}
	data = append(data, '\n')
	if len(data) > maxOutcomeRecordBytes {
		return errors.New("outcome record exceeds 1 MiB")
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	root, err := os.OpenRoot(l.parent)
	if err != nil {
		return fmt.Errorf("open outcome parent: %w", err)
	}
	defer func() { _ = root.Close() }()

	parentInfo, err := root.Stat(".")
	if err != nil || !os.SameFile(parentInfo, l.parentInfo) {
		return errors.New("outcome parent changed after initialization")
	}
	pre, err := root.Lstat(l.name)
	if err != nil || !os.SameFile(pre, l.targetInfo) {
		return errors.New("outcome ledger changed after initialization")
	}
	if err := validateOutcomeTarget(pre); err != nil {
		return err
	}
	file, err := root.OpenFile(l.name, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		return fmt.Errorf("open outcome ledger: %w", err)
	}
	post, verifyErr := verifyOutcomeFile(root, l.name, file, l.targetInfo)
	if verifyErr != nil {
		_ = file.Close()
		return verifyErr
	}
	if !os.SameFile(post, pre) {
		_ = file.Close()
		return errors.New("outcome ledger changed while opening")
	}
	if err := ctx.Err(); err != nil {
		_ = file.Close()
		return err
	}
	n, writeErr := file.Write(data)
	if writeErr != nil {
		_ = file.Close()
		return fmt.Errorf("append outcome: %w", writeErr)
	}
	if n != len(data) {
		_ = file.Close()
		return errors.New("append outcome: short write")
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		return fmt.Errorf("sync outcome: %w", err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("close outcome: %w", err)
	}
	return nil
}

func validateOutcomeTarget(info fs.FileInfo) error {
	if !info.Mode().IsRegular() || info.Mode().Perm()&0o077 != 0 || info.Mode().Perm()&0o600 != 0o600 {
		return errors.New("outcome ledger must be an owner-readable, owner-writable regular file with mode 0600")
	}
	return nil
}

func verifyOutcomeFile(root *os.Root, name string, file *os.File, bound fs.FileInfo) (fs.FileInfo, error) {
	descriptor, err := file.Stat()
	if err != nil || !descriptor.Mode().IsRegular() {
		return nil, errors.New("outcome descriptor is not regular")
	}
	post, err := root.Lstat(name)
	if err != nil || !os.SameFile(descriptor, post) || (bound != nil && !os.SameFile(descriptor, bound)) {
		return nil, errors.New("outcome ledger changed while opening")
	}
	if err := validateOutcomeTarget(post); err != nil {
		return nil, err
	}
	return post, nil
}
