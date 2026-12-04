package gitexec

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/dotcommander/pan/internal/ownedprocess"
)

func fixture(mode string) *exec.Cmd {
	cmd := exec.Command(os.Args[0], "-test.run=^TestGitFixture$")
	cmd.Env = append(os.Environ(), "PAN_GITEXEC_FIXTURE="+mode)
	return cmd
}

func TestGitFixture(t *testing.T) {
	switch os.Getenv("PAN_GITEXEC_FIXTURE") {
	case "":
		return
	case "output":
		_, _ = io.WriteString(os.Stdout, strings.Repeat("x", 8192))
	case "exit":
		os.Exit(7)
	case "wait":
		_, _ = io.WriteString(os.Stdout, "ready\x00")
		_, _ = io.Copy(io.Discard, os.Stdin)
	}
	os.Exit(0)
}

func TestCommandEnvironment(t *testing.T) {
	t.Parallel()
	cmd := Command(".", "status", "--short")
	cmd.Env = []string{"GIT_TERMINAL_PROMPT=1", "GIT_OPTIONAL_LOCKS=1", "OTHER=value"}
	prepare(cmd)
	for _, want := range []string{"GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0", "GIT_NO_LAZY_FETCH=1", "GIT_NO_REPLACE_OBJECTS=1", "OTHER=value"} {
		if !strings.Contains(strings.Join(cmd.Env, "\n"), want) {
			t.Fatalf("missing %q in %v", want, cmd.Env)
		}
	}
	if strings.Count(strings.Join(cmd.Args, " "), "--no-optional-locks") != 1 {
		t.Fatalf("args %v", cmd.Args)
	}
}

func TestReadLifecycle(t *testing.T) {
	t.Parallel()
	t.Run("overflow", func(t *testing.T) {
		t.Parallel()
		_, err := Read(t.Context(), fixture("output"), ownedprocess.Limits{StdoutBytes: 16}, func(r io.Reader) error { _, err := io.Copy(io.Discard, r); return err })
		if !errors.Is(err, ownedprocess.ErrOutputLimit) {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("exit status", func(t *testing.T) {
		t.Parallel()
		_, err := Read(t.Context(), fixture("exit"), ownedprocess.Limits{StdoutBytes: 16}, func(r io.Reader) error { _, err := io.Copy(io.Discard, r); return err })
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 7 {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("early stop", func(t *testing.T) {
		t.Parallel()
		input, output, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = input.Close(); _ = output.Close() })
		cmd := fixture("wait")
		cmd.Stdin = input
		_, err = Read(t.Context(), cmd, ownedprocess.Limits{StdoutBytes: 16}, func(r io.Reader) error { data := make([]byte, 6); _, err := io.ReadFull(r, data); return err })
		if err != nil {
			t.Fatal(err)
		}
	})
	t.Run("cancelled", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		_, err := Read(ctx, fixture("output"), ownedprocess.Limits{StdoutBytes: 16}, func(r io.Reader) error { _, err := io.Copy(io.Discard, r); return err })
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("got %v", err)
		}
	})
}

func TestRetainedStderrDrains(t *testing.T) {
	t.Parallel()
	writer := retainedOutput{limit: 4}
	n, err := writer.Write([]byte("123456789"))
	if err != nil || n != 9 || string(writer.data) != "1234" || !writer.truncated {
		t.Fatal("stderr capture failed")
	}
}
