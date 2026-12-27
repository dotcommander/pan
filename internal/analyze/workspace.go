package analyze

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/dotcommander/pan/internal/config"
	"github.com/dotcommander/pan/internal/sys"
)

// Workspace loads bounded, cache-backed snapshots without an app middleman.
type Workspace struct {
	Config   config.Config
	CacheDir string
	LiveOnly bool
}

func (w Workspace) WithExclusions(paths []string) Workspace {
	if len(paths) == 0 {
		return w
	}
	cfg := w.Config.Normalized()
	cfg.Exclude = config.NormalizeExcludes(slices.Concat(cfg.Exclude, paths))
	w.Config = cfg
	return w
}

func (w Workspace) SourceConfig(ctx context.Context, root string) config.Config {
	cfg := w.Config.Normalized()
	if local, err := config.LoadRepoLocal(root); err == nil && local != nil {
		cfg = cfg.MergeRepoLocal(*local)
	}
	ignored := gitIgnoredPaths(ctx, root)
	ignored = append(ignored, ".work")
	cfg.Exclude = config.NormalizeExcludes(append(cfg.Exclude, ignored...))
	return cfg
}

func (w Workspace) Snapshot(ctx context.Context, root string) (Snapshot, error) {
	return w.SnapshotWithConfig(ctx, root, w.SourceConfig(ctx, root))
}

// Capture builds a live, non-cached snapshot using SourceConfig exclusions
// so ignored and workspace scratch paths do not exhaust capture budgets.
func (w Workspace) Capture(ctx context.Context, root string) (Snapshot, error) {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return Snapshot{}, fmt.Errorf("resolve repository root: %w", err)
	}
	cfg := w.SourceConfig(ctx, absRoot)
	snap, err := Capture(ctx, absRoot, cfg)
	if err != nil {
		return snap, err
	}
	snap.Status.Snapshot = &SnapshotInfo{
		ID:        SnapshotID(cfg, snap, ManifestFromSnapshot(snap)),
		Source:    "live",
		Freshness: "verified_at_start",
		CheckedAt: time.Now().UTC(),
	}
	return snap, nil
}

func (w Workspace) SnapshotWithMaxBytes(ctx context.Context, root string, maxBytes int64) (Snapshot, error) {
	cfg := w.SourceConfig(ctx, root)
	if maxBytes > 0 {
		cfg.MaxFileBytes = maxBytes
	}
	return w.SnapshotWithConfig(ctx, root, cfg)
}

func (w Workspace) SnapshotWithConfig(ctx context.Context, root string, cfg config.Config) (Snapshot, error) {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return Snapshot{}, fmt.Errorf("resolve repository root: %w", err)
	}
	fallbackReason := ""
	if !w.LiveOnly {
		if dir, err := w.entryCacheDir(absRoot); err == nil {
			if cached, status, loadErr := LoadValidatedCache(ctx, absRoot, dir, cfg); loadErr == nil {
				return cached, nil
			} else {
				fallbackReason = status.Reason
			}
		} else {
			fallbackReason = "cache_directory_unavailable"
		}
	}
	snap, err := Build(ctx, absRoot, cfg)
	if err != nil {
		return Snapshot{}, err
	}
	snap.Instructions = extractInstructions(snap, cfg.MaxInstructions)
	snap.Status.Snapshot = &SnapshotInfo{
		ID:        SnapshotID(cfg, snap, ManifestFromSnapshot(snap)),
		Source:    "live",
		Freshness: "verified_at_start",
		CheckedAt: time.Now().UTC(),
	}
	if fallbackReason != "" {
		snap.Diagnostics = append(snap.Diagnostics, Diagnostic{Level: "info", Message: "snapshot cache fallback: " + fallbackReason})
	}
	return snap, nil
}

func (w Workspace) CacheStatus(ctx context.Context, root, overrideDir string) (CacheStatus, error) {
	absRoot, dir, err := w.resolveCacheTarget(root, overrideDir)
	if err != nil {
		return CacheStatus{}, err
	}
	return InspectCache(ctx, absRoot, dir, w.SourceConfig(ctx, absRoot)), nil
}

func (w Workspace) CacheWarm(ctx context.Context, root, overrideDir string) (Snapshot, CacheStatus, error) {
	absRoot, dir, err := w.resolveCacheTarget(root, overrideDir)
	if err != nil {
		return Snapshot{}, CacheStatus{}, err
	}
	cfg := w.SourceConfig(ctx, absRoot)
	live := w
	live.LiveOnly = true
	snap, err := live.SnapshotWithConfig(ctx, absRoot, cfg)
	if err != nil {
		return Snapshot{}, CacheStatus{}, err
	}
	if _, err := StoreCache(dir, absRoot, cfg, snap, snap.CapturedStamps); err != nil {
		return snap, CacheStatus{}, err
	}
	status := InspectCache(ctx, absRoot, dir, cfg)
	if !status.Usable || status.Stale {
		return snap, status, fmt.Errorf("cache warm did not produce a fresh usable cache: %s", status.Reason)
	}
	return snap, status, nil
}

func (w Workspace) CacheClear(root, overrideDir string) (CacheClearResult, error) {
	_, dir, err := w.resolveCacheTarget(root, overrideDir)
	if err != nil {
		return CacheClearResult{}, err
	}
	return ClearCache(dir)
}

func (w Workspace) entryCacheDir(absRoot string) (string, error) {
	_, dir, err := w.resolveCacheTarget(absRoot, w.CacheDir)
	return dir, err
}

func (w Workspace) resolveCacheTarget(root, override string) (string, string, error) {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return "", "", err
	}
	base := override
	if base == "" {
		base = w.CacheDir
	}
	if base == "" {
		base, err = DefaultCacheDir()
		if err != nil {
			return "", "", err
		}
	}
	return absRoot, CacheDirFor(base, absRoot), nil
}

func extractInstructions(snap Snapshot, limit int) []string {
	var paths []string
	for _, f := range snap.Files {
		if base := filepath.Base(f.Path); base == "AGENTS.md" || base == "CLAUDE.md" {
			paths = append(paths, f.Path)
		}
	}
	slices.Sort(paths)
	if limit > 0 && len(paths) > limit {
		paths = paths[:limit]
	}
	return paths
}

func gitIgnoredPaths(ctx context.Context, root string) []string {
	if _, err := exec.LookPath("git"); err != nil {
		return nil
	}
	res, err := sys.RunGit(ctx, sys.GitCommand(root, "ls-files", "--others", "--ignored", "--exclude-standard", "-z"), sys.Limits{StdoutBytes: 4 << 20, StderrBytes: 4096})
	if err != nil || len(res.Stdout) == 0 {
		return nil
	}
	return strings.Split(strings.TrimRight(string(res.Stdout), "\x00"), "\x00")
}
