package scan

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/dotcommander/pan/internal/analyze"
	"github.com/dotcommander/pan/internal/config"
	"github.com/dotcommander/pan/internal/lsp"
	"github.com/dotcommander/pan/internal/ranking"
	"github.com/dotcommander/pan/internal/sys"
)

// AuditOptions selects deterministic review packets.
type AuditOptions struct {
	Limit              int
	Language           string
	Intent             string
	IncludePaths       []string
	IncludeClasses     []string
	HistoryWindow      int
	RefactorSignatures bool
}

// Validate rejects invalid audit selectors before a snapshot is built.
func (o AuditOptions) Validate() error {
	if o.Limit < 0 {
		return errors.New("audit limit must not be negative")
	}
	if o.HistoryWindow < 0 {
		return errors.New("history window must not be negative")
	}
	for _, class := range o.IncludeClasses {
		if !sys.ValidFileClass(class) {
			return fmt.Errorf("unknown file class %q", class)
		}
	}
	return (EffectsOptions{Language: o.Language}).Validate()
}

// FilterSnapshot orders snap.Files by ranking intent and restricts to language.
func FilterSnapshot(snap analyze.Snapshot, options AuditOptions) analyze.Snapshot {
	ranked := ranking.Rank(snap, sys.ModulePathBytes(snap.Captured["go.mod"]), ranking.Options{Intent: options.Intent})
	byPath := make(map[string]analyze.File, len(snap.Files))
	for _, file := range snap.Files {
		byPath[file.Path] = file
	}
	filtered := snap
	filtered.Files = make([]analyze.File, 0, len(snap.Files))
	for _, item := range ranked {
		if options.Language != "" && item.Language != options.Language {
			continue
		}
		filtered.Files = append(filtered.Files, byPath[item.Path])
	}
	return filtered
}

// ApplyEffectScores copies ranking scores onto effect rows.
func ApplyRankingEffectScores(report *EffectsReport, snap analyze.Snapshot) {
	ranked := ranking.Rank(snap, sys.ModulePathBytes(snap.Captured["go.mod"]), ranking.Options{})
	scores := make(map[string]int, len(ranked))
	for _, file := range ranked {
		scores[file.Path] = file.Score
	}
	ApplyEffectScores(report, scores)
}

// ParseBoundaryFlags converts repeatable "path=kind" flags into a structure policy.
func ParseBoundaryFlags(flags []string) (*config.StructureRules, error) {
	if len(flags) == 0 {
		return nil, nil
	}
	rules := &config.StructureRules{}
	for _, flag := range flags {
		path, kind, ok := strings.Cut(flag, "=")
		if !ok || path == "" || kind == "" {
			return nil, fmt.Errorf("boundary %q: want path=kind", flag)
		}
		rules.Boundaries = append(rules.Boundaries, config.StructureBoundary{Path: path, Kind: kind})
	}
	if err := rules.Validate(); err != nil {
		return nil, err
	}
	return rules, nil
}

// OrphansWithLSP returns bounded unused symbol candidates, preferring
// configured language-server reference evidence when workspace freshness holds.
func OrphansWithLSP(ctx context.Context, ws analyze.Workspace, root string, top int, includeUnexported bool) (analyze.Snapshot, OrphanReport, error) {
	snap, err := ws.Snapshot(ctx, root)
	if err != nil {
		return analyze.Snapshot{}, OrphanReport{}, err
	}
	if !snap.Status.Complete {
		report, err := OrphansWithOptions(ctx, snap, OrphanOptions{Top: top, IncludeUnexported: includeUnexported})
		return snap, report, err
	}
	cfg := ws.SourceConfig(ctx, snap.Root)
	service := lsp.NewService(cfg.Lsp, cfg.Exclude)
	if !orphanWorkspaceFresh(ctx, snap, cfg) {
		snap = orphanStaleSnapshot(snap)
		report, err := OrphansWithOptions(ctx, snap, OrphanOptions{Top: top, IncludeUnexported: includeUnexported})
		return snap, report, err
	}
	var report OrphanReport
	semanticUsed := false
	err = service.WithSession(ctx, snap.Root, func(file string) ([]byte, bool) {
		rel, relErr := filepath.Rel(snap.Root, file)
		if relErr != nil || !filepath.IsLocal(rel) {
			return nil, false
		}
		return snap.Source(filepath.ToSlash(rel))
	}, func(session *lsp.Session) error {
		report, err = OrphansWithOptions(ctx, snap, OrphanOptions{
			Top:               top,
			IncludeUnexported: includeUnexported,
			Lookup: func(ctx context.Context, candidate OrphanCandidate) (ReferenceResult, error) {
				references, referenceErr := session.References(ctx, filepath.Join(snap.Root, filepath.FromSlash(candidate.File)), candidate.Line, candidate.Name)
				if referenceErr != nil {
					return ReferenceResult{}, referenceErr
				}
				result := ReferenceResult{Available: references.Result.Status == "ok" && len(references.Result.Truncations) == 0}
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
			},
		})
		return err
	})
	if err == nil && semanticUsed && !orphanWorkspaceFresh(ctx, snap, cfg) {
		snap = orphanStaleSnapshot(snap)
		report, err = OrphansWithOptions(ctx, snap, OrphanOptions{Top: top, IncludeUnexported: includeUnexported})
	}
	return snap, report, err
}

func orphanWorkspaceFresh(ctx context.Context, snap analyze.Snapshot, cfg config.Config) bool {
	cfg = cfg.Normalized()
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
		live, err := sys.ReadRootFile(snap.Root, path, int64(len(captured)))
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
