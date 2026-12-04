package gitexec

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"

	"github.com/dotcommander/pan/internal/ownedprocess"
)

// Session owns interactive Git pipes and one process waiter.
type Session struct {
	Stdin   io.WriteCloser
	Stdout  io.ReadCloser
	process *ownedprocess.Process
	ctx     context.Context
	cancel  context.CancelFunc
	stderr  *retainedOutput
}

// Open starts an interactive command with bounded diagnostic retention. The
// caller bounds individual responses and finishes the session through Wait.
func Open(ctx context.Context, cmd *exec.Cmd, stderrLimit int) (*Session, error) {
	if stderrLimit < 0 {
		return nil, errors.New("negative Git stderr limit")
	}
	inputR, inputW, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	outputR, outputW, err := os.Pipe()
	if err != nil {
		_ = inputR.Close()
		_ = inputW.Close()
		return nil, err
	}
	childCtx, cancel := context.WithCancel(ctx)
	stderr := &retainedOutput{limit: stderrLimit}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = inputR, outputW, stderr
	process, err := Start(childCtx, cmd)
	_ = inputR.Close()
	_ = outputW.Close()
	if err != nil {
		cancel()
		_ = inputW.Close()
		_ = outputR.Close()
		return nil, err
	}
	session := &Session{Stdin: inputW, Stdout: outputR, process: process, ctx: ctx, cancel: cancel, stderr: stderr}
	// Wait always cancels this observer; cancellation wakes pending pipe reads.
	go func() { <-childCtx.Done(); _ = inputW.Close(); _ = outputR.Close() }()
	return session, nil
}

// Wait closes requests, reaps the process tree, and releases all pipe endpoints.
func (s *Session) Wait() (ownedprocess.Result, error) {
	_ = s.Stdin.Close()
	err := s.process.Wait()
	s.cancel()
	_ = s.Stdout.Close()
	result := ownedprocess.Result{Stderr: s.stderr.data, StderrTruncated: s.stderr.truncated}
	if s.ctx.Err() != nil {
		return result, errors.Join(s.ctx.Err(), err)
	}
	return result, err
}
