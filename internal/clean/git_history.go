package clean

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/dotcommander/pan/internal/gitexec"
	"github.com/dotcommander/pan/internal/ownedprocess"
)

// Deletion evidence has its own commit window. Staleness searches as far back
// as necessary, independently of the deletion window.
func (g *gitInfo) loadHistory(ctx context.Context, root string, opts Options, files []FileInfo) {
	if !g.available || !g.insideRepo {
		return
	}
	g.loadStaleness(ctx, root, opts, files)
	_ = gitHistory(ctx, root, []string{"--all", "--no-merges", "-n", strconv.Itoa(opts.Rules.MaxHistoryCommits)}, func(_ time.Time, status, path string) bool {
		if status == "D" {
			g.deleted[path] = true
		}
		return false
	})
}

func (g *gitInfo) loadStaleness(ctx context.Context, root string, opts Options, files []FileInfo) {
	pending := make(map[string]bool)
	for _, file := range files {
		path := g.repoRelative(file.RelPath)
		if !file.IsDir && g.tracked[path] {
			pending[path] = true
		}
	}
	if len(pending) == 0 || ctx.Err() != nil {
		return
	}
	now := opts.now()
	// A whole-history walk and a path-limited walk can simplify merges
	// differently. Only linear history proves the same first change for all
	// paths. Ambiguous history uses the original exact per-path query.
	merges, err := gitRun(ctx, root, "rev-list", "--all", "--min-parents=2", "--max-count=1")
	if err == nil && strings.TrimSpace(merges) == "" {
		_ = gitHistory(ctx, root, []string{"--all", "--no-merges"}, func(when time.Time, _ string, path string) bool {
			if pending[path] {
				g.staleDays[path] = int(now.Sub(when).Hours() / 24)
				delete(pending, path)
			}
			return len(pending) == 0
		})
	}
	// A stream limit or inconclusive history must never turn missing evidence
	// into a fresh timestamp. Preserve literal path handling for every fallback.
	for _, file := range files {
		path := g.repoRelative(file.RelPath)
		if !pending[path] || ctx.Err() != nil {
			continue
		}
		delete(pending, path)
		out, err := gitRun(ctx, root, "--literal-pathspecs", "log", "--all", "--no-merges", "-1", "--format=%cI", "--", file.RelPath)
		if err != nil {
			continue
		}
		when, err := time.Parse(time.RFC3339, strings.TrimSpace(out))
		if err == nil {
			g.staleDays[path] = int(now.Sub(when).Hours() / 24)
		}
	}
}

// gitHistory streams NUL-framed status/path pairs. Names can contain tabs,
// newlines and format-marker bytes. A true visitor result stops and reaps Git.
func gitHistory(ctx context.Context, root string, selection []string, visit func(time.Time, string, string) bool) error {
	args := append([]string{"log"}, selection...)
	args = append(args, "--format=format:%x00%ct%x00%P%x00", "--name-status", "-z", "--", ":(top)")
	_, err := gitexec.Read(ctx, gitCommand(ctx, root, args...), ownedprocess.Limits{StdoutBytes: maxGitOutputBytes, StderrBytes: 4 << 10}, func(source io.Reader) error {
		return readGitHistory(source, visit)
	})
	return err
}

func readGitHistory(source io.Reader, visit func(time.Time, string, string) bool) error {
	reader := bufio.NewReader(source)
	token := func() (string, error) {
		value, err := reader.ReadString(0)
		if err == io.EOF && value != "" {
			err = io.ErrUnexpectedEOF
		}
		return strings.TrimSuffix(value, "\x00"), err
	}
	for {
		stamp, err := token()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if stamp == "" {
			continue
		}
		seconds, err := strconv.ParseInt(stamp, 10, 64)
		if err != nil {
			return fmt.Errorf("invalid Git history timestamp: %w", err)
		}
		if _, err := token(); err != nil { // parent hashes
			return io.ErrUnexpectedEOF
		}
		for {
			status, err := token()
			if err == io.EOF {
				return nil
			}
			if err != nil {
				return err
			}
			if status == "" {
				break
			}
			status = strings.TrimPrefix(status, "\n")
			path, err := token()
			if err != nil {
				return io.ErrUnexpectedEOF
			}
			when := time.Unix(seconds, 0)
			// A copy changes its destination. A modified source has a separate
			// status record, which supplies its own timestamp evidence.
			if !strings.HasPrefix(status, "C") && visit(when, status, path) {
				return nil
			}
			if strings.HasPrefix(status, "R") || strings.HasPrefix(status, "C") {
				target, err := token()
				if err != nil {
					return io.ErrUnexpectedEOF
				}
				if visit(when, status, target) {
					return nil
				}
			}
		}
	}
}
