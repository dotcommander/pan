package clean

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/dotcommander/pan/internal/gitexec"
	"github.com/dotcommander/pan/internal/ownedprocess"
)

// maxGitOutputBytes bounds every git plumbing read, mirroring the scan
// package's hygiene bound.
const maxGitOutputBytes = 4 << 20

// gitInfo is the read-only repository view used to enrich walked files.
// When available is false the repository state could not be read and every
// cleanup decision is suppressed. When insideRepo is false the root is not
// a work tree, which is not an error: every file is simply untracked.
type gitInfo struct {
	available  bool
	insideRepo bool
	prefix     string // repo-root-relative prefix of the scan root, slash form
	tracked    map[string]bool
	ignored    map[string]bool
	staleDays  map[string]int
	deleted    map[string]bool
	cause      string
}

// loadGitInfo probes the work tree and reads tracked/ignored path sets plus
// a bounded history window. Every git invocation is a direct argv plumbing
// command with bounded output; no shell is involved.
func loadGitInfo(ctx context.Context, root string) gitInfo {
	info := gitInfo{available: true, tracked: map[string]bool{}, ignored: map[string]bool{}, staleDays: map[string]int{}, deleted: map[string]bool{}}

	inside, err := gitRun(ctx, root, "rev-parse", "--is-inside-work-tree")
	if err != nil {
		if isNotARepository(err) {
			return info // plain directory: everything untracked
		}
		info.available = false
		info.cause = err.Error()
		return info
	}
	if strings.TrimSpace(inside) != "true" {
		info.available = false
		info.cause = "inside git directory or bare repository"
		return info
	}
	info.insideRepo = true

	prefixOut, err := gitRun(ctx, root, "rev-parse", "--show-prefix")
	if err != nil {
		info.available = false
		info.cause = err.Error()
		return info
	}
	info.prefix = strings.TrimSuffix(prefixOut, "\n")

	trackedOut, err := gitRun(ctx, root, "ls-files", "--full-name", "--cached", "-z")
	if err != nil {
		info.available = false
		info.cause = err.Error()
		return info
	}
	for _, p := range splitNUL(trackedOut) {
		info.tracked[p] = true
	}

	ignoredOut, err := gitRun(ctx, root, "ls-files", "--full-name", "--others", "--ignored", "--exclude-standard", "-z")
	if err != nil {
		info.available = false
		info.cause = err.Error()
		return info
	}
	for _, p := range splitNUL(ignoredOut) {
		info.ignored[p] = true
	}

	return info
}

// repoRelative maps a scan-root-relative path to its repository-root key.
func (g gitInfo) repoRelative(rel string) string {
	return g.prefix + filepath.ToSlash(rel)
}

// mark applies repository state onto walked files. Tracked and ignored come
// from the index and exclude views; staleness applies to tracked files at or
// beyond the configured threshold; orphaned flags untracked paths deleted in
// the bounded history window but still present on disk.
func (g gitInfo) mark(files []FileInfo, opts Options) {
	threshold := opts.staleDays()
	for i := range files {
		if files[i].IsDir {
			continue
		}
		if !g.available {
			files[i].GitStateUnknown = true
			continue
		}
		key := g.repoRelative(files[i].RelPath)
		files[i].Tracked = g.tracked[key]
		if files[i].Tracked {
			if days, found := g.staleDays[key]; found && days >= threshold {
				files[i].StaleDays = days
			}
		} else if g.deleted[key] {
			files[i].Orphaned = true
		}
		if !files[i].Tracked {
			files[i].Ignored = g.ignored[key]
		}
	}
}

type gitCommandFactoryKey struct{}

// gitRun executes one git plumbing command in dir with bounded output.
// stdout is capped at maxGitOutputBytes; stderr is capped at 4 KiB.
func gitRun(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := gitCommand(ctx, dir, args...)
	result, err := gitexec.Run(ctx, cmd, ownedprocess.Limits{
		StdoutBytes: maxGitOutputBytes,
		StderrBytes: 4 << 10,
	})
	if err != nil {
		if errors.Is(err, ownedprocess.ErrOutputLimit) {
			return "", fmt.Errorf("git %s output exceeded %d bytes: %w", args[0], maxGitOutputBytes, err)
		}
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		reason := strings.TrimSpace(string(result.Stderr))
		if reason == "" {
			return "", fmt.Errorf("git %s: %w", args[0], err)
		}
		return "", fmt.Errorf("git %s: %w: %s", args[0], err, reason)
	}
	return string(result.Stdout), nil
}

func gitCommand(ctx context.Context, dir string, args ...string) *exec.Cmd {
	if factory, ok := ctx.Value(gitCommandFactoryKey{}).(func(dir string, args ...string) *exec.Cmd); ok {
		return factory(dir, args...)
	}
	return gitexec.Command(dir, args...)
}

func splitNUL(out string) []string {
	if out == "" {
		return nil
	}
	return strings.Split(strings.TrimRight(out, "\x00"), "\x00")
}

func isNotARepository(err error) bool {
	return strings.Contains(err.Error(), "not a git repository")
}
