package app

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"

	"github.com/dotcommander/pan/internal/analyze"
	"github.com/dotcommander/pan/internal/config"
	"github.com/dotcommander/pan/internal/lsp"
	"github.com/dotcommander/pan/internal/repo"
	"github.com/dotcommander/pan/internal/scan"
)

// Orphans returns bounded unused-export candidates, preferring configured
// language-server reference evidence when it is available.
func (s Service) Orphans(ctx context.Context, root string, top int) (analyze.Snapshot, scan.OrphanReport, error) {
	snap, err := s.Snapshot(ctx, root)
	if err != nil {
		return analyze.Snapshot{}, scan.OrphanReport{}, err
	}
	return s.orphansFromSnapshot(ctx, snap, top)
}

func (s Service) orphansFromSnapshot(ctx context.Context, snap analyze.Snapshot, top int) (analyze.Snapshot, scan.OrphanReport, error) {
	if !snap.Status.Complete {
		report, err := scan.Orphans(ctx, snap, top)
		return snap, report, err
	}
	cfg := s.sourceAnalysisConfig(ctx, snap.Root)
	service := lsp.NewService(cfg.Lsp, cfg.Exclude)
	if !orphanWorkspaceFresh(ctx, snap, cfg) {
		snap = orphanStaleSnapshot(snap)
		report, err := scan.Orphans(ctx, snap, top)
		return snap, report, err
	}
	var report scan.OrphanReport
	var err error
	semanticUsed := false
	err = service.WithSession(ctx, snap.Root, func(file string) ([]byte, bool) {
		rel, err := filepath.Rel(snap.Root, file)
		if err != nil || !filepath.IsLocal(rel) {
			return nil, false
		}
		return snap.Source(filepath.ToSlash(rel))
	}, func(session *lsp.Session) error {
		report, err = scan.OrphansWithReferences(ctx, snap, top, func(ctx context.Context, candidate scan.OrphanCandidate) (scan.ReferenceResult, error) {
			references, referenceErr := session.References(ctx, filepath.Join(snap.Root, filepath.FromSlash(candidate.File)), candidate.Line, candidate.Name)
			if referenceErr != nil {
				return scan.ReferenceResult{}, referenceErr
			}
			result := scan.ReferenceResult{Available: references.Result.Status == "ok" && len(references.Result.Truncations) == 0}
			semanticUsed = semanticUsed || result.Available
			for _, location := range references.Result.Locations {
				if filepath.Clean(location.Path) == filepath.Clean(filepath.Join(snap.Root, filepath.FromSlash(candidate.File))) && location.Range.Start.Line+1 == candidate.Line {
					continue
				}
				if strings.HasSuffix(location.Path, "_test.go") {
					result.Test++
				} else {
					result.NonTest++
				}
			}
			return result, nil
		})
		return err
	})
	if err == nil && semanticUsed && !orphanWorkspaceFresh(ctx, snap, cfg) {
		snap = orphanStaleSnapshot(snap)
		report, err = scan.Orphans(ctx, snap, top)
	}
	return snap, report, err
}

// orphanWorkspaceFresh fences semantic workspace results against captured source.
// Servers may inspect unopened files on disk, so didOpen alone cannot prove freshness.
func orphanWorkspaceFresh(ctx context.Context, snap analyze.Snapshot, cfg config.Config) bool {
	cfg = cfg.Normalized()
	// Stamps shares analysis admission and exclusion rules, and includes paths
	// beyond capture bounds. Any new relevant path invalidates negative evidence.
	inventory, err := analyze.Stamps(ctx, snap.Root, cfg)
	if err != nil {
		return false
	}
	expected := make(map[string]bool)
	for _, file := range snap.Files {
		if orphanRelevantPath(file.Path) {
			expected[file.Path] = true
		}
	}
	for path := range inventory {
		if orphanRelevantPath(path) && !expected[path] {
			return false
		}
	}
	for path := range expected {
		if _, ok := inventory[path]; !ok || ctx.Err() != nil {
			return false
		}
		captured, ok := snap.Source(path)
		if !ok {
			return false
		}
		live, err := repo.ReadFile(snap.Root, path, int64(len(captured)))
		if err != nil || !bytes.Equal(captured, live) {
			return false
		}
	}
	after, err := analyze.Stamps(ctx, snap.Root, cfg)
	if err != nil {
		return false
	}
	for path, before := range inventory {
		if orphanRelevantPath(path) && after[path] != before {
			return false
		}
	}
	for path := range after {
		if orphanRelevantPath(path) && !expected[path] {
			return false
		}
	}
	return true
}

func orphanRelevantPath(path string) bool {
	return analyze.LanguageForPath(path) == analyze.LanguageGo || filepath.Base(path) == "go.mod" || filepath.Base(path) == "go.work"
}

func orphanStaleSnapshot(snap analyze.Snapshot) analyze.Snapshot {
	snap.Status.Complete = false
	if snap.Status.Snapshot != nil {
		info := *snap.Status.Snapshot
		info.Freshness = "stale"
		snap.Status.Snapshot = &info
	}
	snap.Diagnostics = append(append([]analyze.Diagnostic(nil), snap.Diagnostics...), analyze.Diagnostic{
		Level: "warning", Message: "workspace changed after capture; unused-symbol evidence is incomplete",
	})
	return snap
}
