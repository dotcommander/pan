package review

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/dotcommander/pan/internal/analyze"
	"github.com/dotcommander/pan/internal/ranking"
	"github.com/dotcommander/pan/internal/retrieval"
	"github.com/dotcommander/pan/internal/scan"
	"github.com/dotcommander/pan/internal/sys"
)

const DefaultChangeDays = 30

// ReportOptions controls local report collection and deterministic selection.
type ReportOptions struct {
	Review   Options
	Days     int
	MaxBytes int64
	Patterns string
}

// BriefHygiene summarizes workspace hygiene for review brief output.
type BriefHygiene struct {
	Counts        scan.HygieneCounts `json:"counts"`
	UntrackedCode []string           `json:"untracked_code,omitempty"`
	Details       []string           `json:"details_command,omitempty"`
	Note          string             `json:"note,omitempty"`
}

// ComposeSnapshot derives the deterministic audit report from one finalized snapshot.
func ComposeSnapshot(ctx context.Context, snap analyze.Snapshot, top int) (Report, error) {
	sources, err := scan.ReviewSources(ctx, snap, scan.ReviewSourceOptions{})
	if err != nil {
		return Report{}, err
	}
	paths, err := ReportPaths(snap)
	if err != nil {
		return Report{}, err
	}
	hygiene := scan.Hygiene(ctx, snap.Root, snap)
	changes := scan.ChangesForSnapshot(ctx, snap.Root, snap, DefaultChangeDays, 0, time.Time{})
	return Compose(Packets{Root: snap.Root, Overview: scan.Overview(snap), Risks: sources.Risks, Surface: sources.Surface, Effects: sources.Effects, Hygiene: hygiene, Changes: changes, Paths: paths}, top), nil
}

// BuildReport collects one bounded snapshot and applies deterministic report options.
func BuildReport(ctx context.Context, ws analyze.Workspace, root string, options ReportOptions) (analyze.Snapshot, Report, error) {
	snap, report, err := collectReport(ctx, ws, root, options)
	if err != nil {
		return analyze.Snapshot{}, Report{}, err
	}
	report, err = ApplyOptions(report, options.Review)
	if err != nil {
		return analyze.Snapshot{}, Report{}, err
	}
	return snap, report, nil
}

// BuildSelectionDocument collects one snapshot and emits its selection preview.
func BuildSelectionDocument(ctx context.Context, ws analyze.Workspace, root string, options ReportOptions) (analyze.Snapshot, SelectionDocument, error) {
	snap, report, err := collectReport(ctx, ws, root, options)
	if err != nil {
		return analyze.Snapshot{}, SelectionDocument{}, err
	}
	document, err := NewSelectionDocument(snap.Status, report, options.Review)
	if err != nil {
		return analyze.Snapshot{}, SelectionDocument{}, err
	}
	return snap, document, nil
}

func collectReport(ctx context.Context, ws analyze.Workspace, root string, options ReportOptions) (analyze.Snapshot, Report, error) {
	if options.Days <= 0 {
		options.Days = DefaultChangeDays
	}
	if err := options.Review.Validate(); err != nil {
		return analyze.Snapshot{}, Report{}, err
	}
	snap, err := ws.SnapshotWithMaxBytes(ctx, root, options.MaxBytes)
	if err != nil {
		return analyze.Snapshot{}, Report{}, err
	}
	var patterns *scan.CustomPatterns
	if options.Patterns != "" {
		catalog, loadErr := scan.LoadCustomPatternsFile(options.Patterns)
		if loadErr != nil {
			return analyze.Snapshot{}, Report{}, loadErr
		}
		patterns = &catalog
	}
	sources, err := scan.ReviewSources(ctx, snap, scan.ReviewSourceOptions{Patterns: patterns})
	if err != nil {
		return analyze.Snapshot{}, Report{}, err
	}
	hygiene := scan.Hygiene(ctx, snap.Root, snap)
	changes := scan.ChangesForSnapshot(ctx, snap.Root, snap, options.Days, 0, time.Time{})
	paths, err := ReportPaths(snap)
	if err != nil {
		return analyze.Snapshot{}, Report{}, err
	}
	report := Compose(Packets{Root: snap.Root, Overview: scan.Overview(snap), Risks: sources.Risks, Surface: sources.Surface, Effects: sources.Effects, Hygiene: hygiene, Changes: changes, Paths: paths}, 0)
	return snap, report, nil
}

// BuildReviewBrief composes selected first-read evidence, optional bounded
// history, and exact signature-risk evidence in one local response.
func BuildReviewBrief(ctx context.Context, ws analyze.Workspace, root string, options scan.AuditOptions) (analyze.Snapshot, map[string]any, error) {
	if err := options.Validate(); err != nil {
		return analyze.Snapshot{}, nil, err
	}
	cfg := ws.SourceConfig(ctx, root)
	includes, err := normalizeIncludePaths(root, options.IncludePaths)
	if err != nil {
		return analyze.Snapshot{}, nil, err
	}
	cfg.IncludePaths = includes
	snap, err := ws.SnapshotWithConfig(ctx, root, cfg)
	if err != nil {
		return analyze.Snapshot{}, nil, err
	}
	filtered := scan.FilterSnapshot(snap, options)
	hygiene := scan.Hygiene(ctx, snap.Root, snap)
	sources, err := scan.ReviewSources(ctx, filtered, scan.ReviewSourceOptions{Limit: options.Limit, Language: options.Language})
	if err != nil {
		return analyze.Snapshot{}, nil, err
	}
	intentPaths := []string{}
	for _, file := range ranking.Rank(filtered, sys.ModulePathBytes(snap.Captured["go.mod"]), ranking.Options{Intent: options.Intent}) {
		if file.IntentHits > 0 {
			intentPaths = append(intentPaths, file.Path)
		}
	}
	admittedIncludes := []string{}
	for _, file := range filtered.Files {
		if slices.Contains(includes, file.Path) {
			admittedIncludes = append(admittedIncludes, file.Path)
		}
	}
	paths, err := ReportPaths(filtered)
	if err != nil {
		return analyze.Snapshot{}, nil, err
	}
	report := Compose(Packets{IncludePaths: admittedIncludes, IntentPaths: intentPaths, Overview: scan.Overview(filtered), Risks: sources.Risks, Surface: sources.Surface, Effects: sources.Effects, Changes: scan.Changes(ctx, snap.Root, DefaultChangeDays, options.Limit, time.Time{}), Paths: paths}, options.Limit)
	briefHygiene := BriefHygiene{Counts: hygiene.Counts, UntrackedCode: hygiene.UntrackedCode, Note: hygiene.Note}
	if hygiene.Counts.IgnoredSource > 0 {
		briefHygiene.Details = []string{"pan", "scan", "hygiene", "--repo", "."}
	}
	result := map[string]any{"overview": report.Overview, "read_queue": report.ReadQueue, "workspace_hygiene": briefHygiene, "review_gates": []string{"go test ./...", "go vet ./..."}, "caveat": "Deterministic local evidence; inspect ranked files before changing them."}
	if options.HistoryWindow > 0 {
		history, err := scan.AuditHistory(ctx, snap.Root, options.HistoryWindow)
		if err != nil {
			return analyze.Snapshot{}, nil, err
		}
		result["history"] = history
	}
	if options.RefactorSignatures {
		refactors, err := scan.RefactorSignatures(ctx, snap)
		if err != nil {
			return analyze.Snapshot{}, nil, err
		}
		result["refactor_signatures"] = refactors
	}
	return snap, result, nil
}

// ReviewHTTPMultiRoot compares a committed route inventory with the backend working tree.
func ReviewHTTPMultiRoot(ctx context.Context, ws analyze.Workspace, backend, base string, clientRoots []string) (analyze.Snapshot, retrieval.HTTPReview, error) {
	report := retrieval.HTTPReview{Changes: []retrieval.HTTPRouteChange{}, Findings: []retrieval.HTTPClientFinding{}}
	root, err := retrieval.CanonicalTraceRoot(backend)
	if err != nil {
		return analyze.Snapshot{}, report, fmt.Errorf("resolve backend root: %w", err)
	}
	roots, err := retrieval.TraceClientRoots(root, clientRoots)
	if err != nil {
		return analyze.Snapshot{}, report, err
	}
	if len(roots) == 0 {
		return analyze.Snapshot{}, report, fmt.Errorf("select at least one client root")
	}
	before, commit, err := HTTPBase(ctx, root, base, ws.Config)
	if err != nil {
		return analyze.Snapshot{}, report, err
	}
	report.BackendRoot, report.BaseCommit = root, commit
	report.BaseAnalysis = before.Status
	report.Scope = "Exact method/path in supported net/http registrations and literal JS/TS fetch. Associations depend on the selected backend. Payloads and deployment routing are outside this review."
	capture := func(ctx context.Context, target string) (analyze.Snapshot, error) {
		snap, err := analyze.Capture(ctx, target, ws.Config)
		if err != nil {
			return snap, err
		}
		snap.Status.Snapshot = &analyze.SnapshotInfo{
			ID:        analyze.SnapshotID(ws.Config, snap, analyze.ManifestFromSnapshot(snap)),
			Source:    "live",
			Freshness: "verified_at_start",
			CheckedAt: time.Now().UTC(),
		}
		return snap, nil
	}
	current, err := capture(ctx, root)
	if err != nil {
		return current, report, err
	}
	oldRoutes, oldGaps, err := retrieval.TraceRoutes(ctx, before)
	if err != nil {
		return current, report, err
	}
	newRoutes, newGaps, err := retrieval.TraceRoutes(ctx, current)
	if err != nil {
		return current, report, err
	}
	for i := range oldGaps {
		oldGaps[i].Reason = "base commit: " + oldGaps[i].Reason
	}
	report.Gaps = append(oldGaps, newGaps...)
	report.Coverage = append(report.Coverage, retrieval.TraceCoverage{Root: root, State: retrieval.TraceCoverageState(current.Status), Analysis: current.Status})
	clients, coverage, gaps, err := retrieval.CaptureTraceClients(ctx, capture, roots)
	if err != nil {
		return current, report, err
	}
	report.Coverage = append(report.Coverage, coverage...)
	report.Gaps = append(report.Gaps, gaps...)
	if err := retrieval.CompareHTTPRoutes(ctx, &report, oldRoutes, newRoutes, clients); err != nil {
		return current, report, err
	}
	if !before.Status.Complete || len(report.Gaps) > 0 || len(report.Truncations) > 0 || slices.ContainsFunc(report.Findings, func(f retrieval.HTTPClientFinding) bool { return f.Omitted != 0 }) {
		current.Status.Complete = false
		current.Status.Limits = append(current.Status.Limits, "HTTP review includes incomplete or bounded evidence")
	}
	for _, scope := range report.Coverage {
		if scope.State != "inspected" {
			current.Status.Complete = false
			current.Status.Limits = append(current.Status.Limits, "HTTP review has partial root coverage")
			break
		}
	}
	return current, report, nil
}

func normalizeIncludePaths(root string, paths []string) ([]string, error) {
	out := make([]string, 0, len(paths))
	for _, selected := range paths {
		if selected == "" || filepath.IsAbs(selected) || !filepath.IsLocal(selected) {
			return nil, fmt.Errorf("include path must be repository-relative: %q", selected)
		}
		clean := filepath.Clean(selected)
		current := root
		for _, part := range strings.Split(clean, string(filepath.Separator)) {
			current = filepath.Join(current, part)
			info, err := os.Lstat(current)
			if err != nil {
				return nil, fmt.Errorf("include path %q: %w", selected, err)
			}
			if info.Mode()&os.ModeSymlink != 0 {
				return nil, fmt.Errorf("include path contains symlink: %q", selected)
			}
		}
		info, err := os.Lstat(current)
		if err != nil {
			return nil, fmt.Errorf("include path %q: %w", selected, err)
		}
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("include path must be a regular file: %q", selected)
		}
		out = append(out, filepath.ToSlash(clean))
	}
	slices.Sort(out)
	return slices.Compact(out), nil
}
