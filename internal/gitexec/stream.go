package gitexec

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"sync"

	"github.com/dotcommander/pan/internal/ownedprocess"
)

type retainedOutput struct {
	mu        sync.Mutex
	data      []byte
	limit     int
	truncated bool
}

func (w *retainedOutput) Write(data []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	n := min(len(data), max(0, w.limit-len(w.data)))
	w.data = append(w.data, data[:n]...)
	w.truncated = w.truncated || n < len(data)
	return len(data), nil
}

type boundedReader struct {
	reader    io.Reader
	remaining int
	eof       bool
}

func (r *boundedReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if r.remaining == 0 {
		var probe [1]byte
		n, err := r.reader.Read(probe[:])
		if n > 0 {
			return 0, ownedprocess.ErrOutputLimit
		}
		r.eof = err == io.EOF
		return 0, err
	}
	p = p[:min(len(p), r.remaining)]
	n, err := r.reader.Read(p)
	r.remaining -= n
	r.eof = err == io.EOF
	return n, err
}

// Read streams bounded stdout to consume. Returning before EOF stops and reaps
// the command. A nil callback result denotes successful intentional early stop.
func Read(ctx context.Context, cmd *exec.Cmd, limits ownedprocess.Limits, consume func(io.Reader) error) (ownedprocess.Result, error) {
	if limits.StdoutBytes < 0 || limits.StderrBytes < 0 || limits.CombinedBytes != 0 {
		return ownedprocess.Result{}, errors.New("invalid Git stream limits")
	}
	reader, writer, err := os.Pipe()
	if err != nil {
		return ownedprocess.Result{}, err
	}
	defer reader.Close()
	stderr := &retainedOutput{limit: limits.StderrBytes}
	cmd.Stdout, cmd.Stderr = writer, stderr
	childCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	process, err := Start(childCtx, cmd)
	_ = writer.Close()
	if err != nil {
		return ownedprocess.Result{}, err
	}
	// Cancellation wakes callback reads. The process owner stops descendants on
	// parent exit, so inherited stdout closes before the callback reaches EOF.
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-childCtx.Done():
			_ = reader.Close()
		case <-done:
		}
	}()
	bounded := &boundedReader{reader: reader, remaining: limits.StdoutBytes}
	readErr := consume(bounded)
	early := !bounded.eof
	if early || readErr != nil {
		_ = process.Stop()
	}
	waitErr := process.Wait()
	result := ownedprocess.Result{Stderr: stderr.data, StderrTruncated: stderr.truncated}
	if ctx.Err() != nil {
		return result, errors.Join(ctx.Err(), readErr, waitErr)
	}
	if readErr != nil {
		return result, readErr
	}
	if early {
		return result, nil
	}
	return result, waitErr
}
