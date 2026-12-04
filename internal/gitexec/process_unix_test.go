//go:build !windows

package gitexec

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/dotcommander/pan/internal/ownedprocess"
)

func descendantFixture(mode, ready string) *exec.Cmd {
	cmd := exec.Command(os.Args[0], "-test.run=^TestGitDescendantFixture$")
	cmd.Env = append(os.Environ(), "PAN_GITEXEC_DESCENDANT="+mode, "PAN_GITEXEC_READY="+ready, "GORACE=atexit_sleep_ms=0")
	return cmd
}

func TestGitDescendantFixture(t *testing.T) {
	t.Parallel()
	mode := os.Getenv("PAN_GITEXEC_DESCENDANT")
	if mode == "" {
		return
	}
	wait := func() { signals := make(chan os.Signal, 1); signal.Notify(signals, syscall.SIGTERM); <-signals }
	if mode == "hold" {
		wait()
		os.Exit(0)
	}
	child := descendantFixture("hold", "")
	child.Stdout, child.Stderr = os.Stdout, os.Stderr
	if err := child.Start(); err != nil {
		os.Exit(2)
	}
	pid := strconv.Itoa(child.Process.Pid)
	if err := os.WriteFile(os.Getenv("PAN_GITEXEC_READY"), []byte(pid), 0o600); err != nil {
		_ = child.Process.Kill()
		os.Exit(3)
	}
	fmt.Println(pid)
	if mode == "cancel" {
		wait()
	}
	os.Exit(0)
}

func TestGitDescendantOwnership(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"parent-exit", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			for _, method := range []string{"capture", "read", "open"} {
				t.Run(method, func(t *testing.T) {
					t.Parallel()
					ctx, cancel := context.WithCancel(t.Context())
					t.Cleanup(cancel)
					ready := filepath.Join(t.TempDir(), "ready")
					cmd := descendantFixture(mode, ready)
					// A short inherited-pipe bound keeps the test independent of the default.
					cmd.WaitDelay = 100 * time.Millisecond
					completed := make(chan error, 1)
					start := time.Now()
					go func() {
						var err error
						switch method {
						case "capture":
							_, err = Run(ctx, cmd, ownedprocess.Limits{StdoutBytes: 128, StderrBytes: 128})
						case "read":
							_, err = Read(ctx, cmd, ownedprocess.Limits{StdoutBytes: 128, StderrBytes: 128}, func(r io.Reader) error { _, err := io.Copy(io.Discard, r); return err })
						case "open":
							var session *Session
							session, err = Open(ctx, cmd, 128)
							if err == nil {
								_, readErr := io.Copy(io.Discard, session.Stdout)
								_, waitErr := session.Wait()
								err = errors.Join(readErr, waitErr)
							}
						}
						completed <- err
					}()
					pid := awaitDescendantPID(t, ready, cancel)
					t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })
					if mode == "cancel" {
						cancel()
					}
					timer := time.NewTimer(3 * time.Second)
					t.Cleanup(func() { timer.Stop() })
					select {
					case err := <-completed:
						if mode == "parent-exit" {
							if ctx.Err() != nil {
								t.Fatalf("caller context cancelled: %v", ctx.Err())
							}
							if !errors.Is(err, exec.ErrWaitDelay) {
								t.Fatalf("missing inherited-pipe failure: %v", err)
							}
						} else if !errors.Is(err, context.Canceled) {
							t.Fatalf("missing cancellation: %v", err)
						}
					case <-timer.C:
						cancel()
						<-completed
						t.Fatal("Git owner did not finish after descendant pipe retention")
					}
					if cmd.ProcessState == nil {
						t.Fatal("immediate parent was not reaped")
					}
					awaitDescendantGone(t, pid)
					t.Logf("terminated parent and descendant %d in %s", pid, time.Since(start))
				})
			}
		})
	}
}

func awaitDescendantPID(t *testing.T, path string, cancel context.CancelFunc) int {
	t.Helper()
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	timer := time.NewTimer(3 * time.Second)
	defer timer.Stop()
	for {
		if data, err := os.ReadFile(path); err == nil {
			pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
			if err == nil {
				return pid
			}
		}
		select {
		case <-ticker.C:
		case <-timer.C:
			cancel()
			t.Fatal("descendant fixture did not start")
		}
	}
}

func awaitDescendantGone(t *testing.T, pid int) {
	t.Helper()
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	timer := time.NewTimer(time.Second)
	defer timer.Stop()
	for {
		if errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
			return
		}
		select {
		case <-ticker.C:
		case <-timer.C:
			t.Fatalf("descendant %d still exists after owner completion", pid)
		}
	}
}
