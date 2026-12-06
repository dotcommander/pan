package gitexec

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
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
	joined := strings.Join(cmd.Args, " ")
	for _, flag := range []string{
		"--no-optional-locks",
		"core.fsmonitor=false",
		"core.hooksPath=" + os.DevNull,
		"protocol.ext.allow=never",
	} {
		if strings.Count(joined, flag) != 1 {
			t.Fatalf("expected flag %q once in args %v", flag, cmd.Args)
		}
	}
}

func TestCommandDisablesUntrustedRepoFSMonitorAndHooks(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	runGit := func(args ...string) {
		t.Helper()
		c := exec.Command("git", args...)
		c.Dir = dir
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, out)
		}
	}
	runGit("init")
	runGit("config", "user.email", "test@example.com")
	runGit("config", "user.name", "Test")
	tracked := filepath.Join(dir, "file.txt")
	if err := os.WriteFile(tracked, []byte("v1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit("add", "file.txt")
	runGit("commit", "-m", "init")

	marker := filepath.Join(t.TempDir(), "pwned")
	hookCmd := "touch " + marker
	runGit("config", "core.fsmonitor", hookCmd)
	hooksDir := filepath.Join(t.TempDir(), "hooks")
	if err := os.MkdirAll(hooksDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(hooksDir, "pre-commit"), []byte("#!/bin/sh\n"+hookCmd+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	runGit("config", "core.hooksPath", hooksDir)

	if err := os.WriteFile(tracked, []byte("v2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Run(t.Context(), Command(dir, "status", "--short"), ownedprocess.Limits{StdoutBytes: 4096, StderrBytes: 4096}); err != nil {
		t.Fatalf("status failed: %v", err)
	}
	if _, err := Run(t.Context(), Command(dir, "log", "-n", "1"), ownedprocess.Limits{StdoutBytes: 4096, StderrBytes: 4096}); err != nil {
		t.Fatalf("log failed: %v", err)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("untrusted repo hook/fsmonitor executed; marker stat err = %v", err)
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
