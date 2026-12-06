// Package gitexec owns bounded Git subprocesses and their descendants.
package gitexec

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/dotcommander/pan/internal/ownedprocess"
)

// Command constructs a direct Git invocation. Callers retain argument authorization.
func Command(dir string, args ...string) *exec.Cmd {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	prepare(cmd)
	return cmd
}

func prepare(cmd *exec.Cmd) {
	// Fixture executables keep their own arguments while sharing process ownership.
	if name := filepath.Base(cmd.Path); name == "git" || name == "git.exe" {
		if len(cmd.Args) == 0 {
			cmd.Args = []string{cmd.Path}
		}
		if len(cmd.Args) < 2 || cmd.Args[1] != "--no-optional-locks" {
			safeFlags := []string{
				"--no-optional-locks",
				"-c", "core.fsmonitor=false",
				"-c", "core.hooksPath=" + os.DevNull,
				"-c", "protocol.ext.allow=never",
			}
			cmd.Args = append(cmd.Args[:1:1], append(safeFlags, cmd.Args[1:]...)...)
		}
	}
	env := cmd.Env
	if env == nil {
		env = os.Environ()
	}
	protected := map[string]string{"GIT_OPTIONAL_LOCKS": "0", "GIT_TERMINAL_PROMPT": "0", "GIT_NO_LAZY_FETCH": "1", "GIT_NO_REPLACE_OBJECTS": "1"}
	filtered := make([]string, 0, len(env)+len(protected))
	for _, entry := range env {
		key, _, _ := strings.Cut(entry, "=")
		if _, exists := protected[key]; !exists {
			filtered = append(filtered, entry)
		}
	}
	for _, key := range []string{"GIT_OPTIONAL_LOCKS", "GIT_TERMINAL_PROMPT", "GIT_NO_LAZY_FETCH", "GIT_NO_REPLACE_OBJECTS"} {
		filtered = append(filtered, key+"="+protected[key])
	}
	cmd.Env = filtered
}

// Run captures output with the caller's independent limits.
func Run(ctx context.Context, cmd *exec.Cmd, limits ownedprocess.Limits) (ownedprocess.Result, error) {
	prepare(cmd)
	return ownedprocess.Run(ctx, cmd, limits)
}

// Start owns the lifetime of a streaming command whose pipes belong to the caller.
func Start(ctx context.Context, cmd *exec.Cmd) (*ownedprocess.Process, error) {
	prepare(cmd)
	return ownedprocess.Start(ctx, cmd)
}
