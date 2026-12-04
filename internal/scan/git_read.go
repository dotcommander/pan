package scan

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/dotcommander/pan/internal/gitexec"
	"github.com/dotcommander/pan/internal/ownedprocess"
)

const maxGitErrorBytes = 4 << 10

// gitReadOnlyCommand reports whether the named git subcommand is a
// read-only operation that readGitBounded may execute; every scan caller
// uses one of these.
func gitReadOnlyCommand(name string) bool {
	switch name {
	case "blame", "describe", "diff", "log", "ls-files", "ls-tree", "rev-parse", "show":
		return true
	}
	return false
}

// gitSubcommand skips one leading `git -c key=value` configuration pair so
// the subcommand itself can be checked against the allowlist.
func gitSubcommand(args []string) (string, bool) {
	i := 0
	if len(args) >= 3 && args[0] == "-c" {
		i = 2
	}
	if i >= len(args) {
		return "", false
	}
	return args[i], gitReadOnlyCommand(args[i])
}

// readGitBounded runs one read-only Git command, retaining at most outputCap
// bytes. Callers own the command arguments, timeout, and output parser; this
// helper owns the shared subprocess, cancellation, and overflow lifecycle.
func readGitBounded(ctx context.Context, root string, outputCap int, args ...string) (string, error) {
	if _, ok := gitSubcommand(args); !ok {
		return "", fmt.Errorf("git subcommand not allowlisted for read-only use: %v", args)
	}
	result, err := gitexec.Run(ctx, gitexec.Command(root, args...), ownedprocess.Limits{StdoutBytes: outputCap, StderrBytes: maxGitErrorBytes})
	if err != nil {
		if errors.Is(err, ownedprocess.ErrOutputLimit) {
			return "", fmt.Errorf("git output exceeded %d bytes: %w", outputCap, err)
		}
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if detail := strings.TrimSpace(string(result.Stderr)); detail != "" {
			return "", fmt.Errorf("git command: %w: %s", err, detail)
		}
		return "", fmt.Errorf("git command: %w", err)
	}
	out := result.Stdout
	return string(out), nil
}
