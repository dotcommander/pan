package review

import (
	"bytes"
	"context"
	"fmt"
	"path"
	"path/filepath"
	"strings"

	"github.com/dotcommander/pan/internal/analyze"
	"github.com/dotcommander/pan/internal/config"
)

const httpBaseTreeBytes = 4 << 20

// HTTPBase captures the Go files relevant to route review from a local commit.
func HTTPBase(ctx context.Context, root, base string, cfg config.Config) (analyze.Snapshot, string, error) {
	snap := analyze.Snapshot{Root: root, Captured: map[string][]byte{}, Status: analyze.Status{Complete: true}}
	prefix, err := impactGit(ctx, root, 4096, "rev-parse", "--show-prefix")
	if err != nil || len(bytes.TrimSpace(prefix)) != 0 {
		return snap, "", fmt.Errorf("HTTP review requires --repo at the backend Git worktree root")
	}
	resolved, err := impactGit(ctx, root, 128, "rev-parse", "--verify", "--end-of-options", base+"^{commit}")
	if err != nil {
		return snap, "", fmt.Errorf("resolve local base commit %q: %w", base, err)
	}
	commit := strings.TrimSpace(string(resolved))
	listing, err := impactGit(ctx, root, httpBaseTreeBytes, "ls-tree", "--full-tree", "-r", "-z", commit)
	if err != nil {
		return snap, "", fmt.Errorf("read bounded base tree: %w", err)
	}
	cfg = cfg.Normalized()
	var total int64
	addSkip := func(name, reason string) {
		snap.Status.Complete = false
		snap.Status.SkippedCount++
		if len(snap.Status.Skipped) < 100 {
			snap.Status.Skipped = append(snap.Status.Skipped, name+" ("+reason+")")
		}
	}
	for entry := range bytes.SplitSeq(listing, []byte{0}) {
		if err := ctx.Err(); err != nil {
			return snap, "", err
		}
		if len(entry) == 0 {
			continue
		}
		meta, raw, valid := bytes.Cut(entry, []byte{'\t'})
		if !valid {
			return snap, "", fmt.Errorf("invalid Git base tree record")
		}
		name := string(raw)
		fields := strings.Fields(string(meta))
		if len(fields) != 3 || path.Clean(name) != name || !filepath.IsLocal(filepath.FromSlash(name)) {
			return snap, "", fmt.Errorf("invalid Git base tree path or metadata")
		}
		if fields[1] == "commit" {
			addSkip(name, "submodule")
			continue
		}
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		if analyze.SourcePathExcluded(name, cfg) {
			addSkip(name, "excluded")
			continue
		}
		if fields[1] != "blob" || (fields[0] != "100644" && fields[0] != "100755") {
			addSkip(name, "not a regular blob")
			continue
		}
		if len(snap.Captured) >= cfg.MaxFiles || total >= cfg.MaxTotalBytes {
			snap.Status.Complete = false
			snap.Status.Limits = append(snap.Status.Limits, "base route source capture limit")
			break
		}
		data, err := impactGit(ctx, root, min(cfg.MaxFileBytes, cfg.MaxTotalBytes-total), "cat-file", "blob", fields[2])
		if err != nil {
			addSkip(name, "unavailable or oversized base blob")
			continue
		}
		total += int64(len(data))
		snap.Captured[name] = data
	}
	return snap, commit, ctx.Err()
}
