// Package sys owns OS, process, Git plumbing, path containment, secret
// redaction, and file-classification primitives.
package sys

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// GitCommand constructs a direct Git invocation. Callers retain argument authorization.
func GitCommand(dir string, args ...string) *exec.Cmd {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	prepareGit(cmd)
	return cmd
}

func prepareGit(cmd *exec.Cmd) {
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

// RunGit captures output with the caller's independent limits.
func RunGit(ctx context.Context, cmd *exec.Cmd, limits Limits) (Result, error) {
	prepareGit(cmd)
	return Run(ctx, cmd, limits)
}

// StartGit owns the lifetime of a streaming command whose pipes belong to the caller.
func StartGit(ctx context.Context, cmd *exec.Cmd) (*Process, error) {
	prepareGit(cmd)
	return Start(ctx, cmd)
}
