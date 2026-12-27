package app

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/dotcommander/pan/internal/analyze"
	"github.com/dotcommander/pan/internal/cache"
	"github.com/dotcommander/pan/internal/config"
	"github.com/dotcommander/pan/internal/ranking"
	"github.com/dotcommander/pan/internal/repo"
	"github.com/dotcommander/pan/internal/retrieval"
	"github.com/dotcommander/pan/internal/review"
	"github.com/dotcommander/pan/internal/scan"
)

// levelInfo is the diagnostic level for advisory notes surfaced inside a
// successful snapshot.
const (
	levelInfo          = "info"
	liveSnapshotSource = "live"
	callsEdgeKind      = "calls"
)

// Deps carries the configuration-bound collaborators every service method
// shares.
type Deps struct {
	Config         config.Config
	SnapshotSource string
	CacheDir       string
}

// Service is the application layer: it builds bounded analysis snapshots
// and derives every command result from them.
type Service struct{ deps Deps }

// New constructs the application service from its dependencies.
func New(deps Deps) Service { return Service{deps: deps} }

// Snapshot builds one bounded analysis snapshot for root, including the
// discovered agent-instruction assets.
func (s Service) Snapshot(ctx context.Context, root string) (analyze.Snapshot, error) {
	return s.buildSnapshot(ctx, root, s.sourceAnalysisConfig(ctx, root))
}

// SnapshotWithMaxBytes applies a report-local source-read bound without
// mutating the service configuration or any target files.
func (s Service) SnapshotWithMaxBytes(ctx context.Context, root string, maxBytes int64) (analyze.Snapshot, error) {
	cfg := s.sourceAnalysisConfig(ctx, root)
	if maxBytes > 0 {
		cfg.MaxFileBytes = maxBytes
	}
	return s.buildSnapshot(ctx, root, cfg)
}

func (s Service) buildSnapshot(ctx context.Context, root string, cfg config.Config) (analyze.Snapshot, error) {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return analyze.Snapshot{}, fmt.Errorf("resolve repository root: %w", err)
	}
	fallbackReason := ""
	if s.deps.SnapshotSource != liveSnapshotSource {
		cached, reason := s.cachedSnapshot(ctx, absRoot, cfg)
		if cached != nil {
			return *cached, nil
		}
		fallbackReason = reason
	}
	snap, err := analyze.Build(ctx, absRoot, cfg)
	if err != nil {
		return analyze.Snapshot{}, err
	}
	snap.Instructions = capturedInstructions(snap, cfg.MaxInstructions)
	// Stamp every live snapshot with a deterministic identity and capture receipt.
	checked := time.Now().UTC()
	snap.Status.Snapshot = &analyze.SnapshotInfo{ID: cache.SnapshotID(cfg, snap, analyze.ManifestFromSnapshot(snap)), Source: liveSnapshotSource, Freshness: "verified_at_start", CheckedAt: checked}
	if fallbackReason != "" {
		snap.Diagnostics = append(snap.Diagnostics, analyze.Diagnostic{Level: levelInfo, Message: "snapshot cache fallback: " + fallbackReason})
	}
	return snap, nil
}

func (s Service) cachedSnapshot(ctx context.Context, root string, cfg config.Config) (*analyze.Snapshot, string) {
	base := s.deps.CacheDir
	if base == "" {
		var err error
		base, err = cache.DefaultDir()
		if err != nil {
			return nil, "cache_directory_unavailable"
		}
	}
	cached, status, err := cache.LoadValidated(ctx, root, cache.DirFor(base, root), cfg)
	if err != nil {
		return nil, status.Reason
	}
	return &cached, ""
}

func capturedInstructions(snap analyze.Snapshot, limit int) []string {
	var paths []string
	for _, file := range snap.Files {
		base := filepath.Base(file.Path)
		if base == "AGENTS.md" || base == "CLAUDE.md" {
			paths = append(paths, file.Path)
		}
	}
	slices.Sort(paths)
	if limit > 0 && len(paths) > limit {
		paths = paths[:limit]
	}
	return paths
}

// Symbols returns the snapshot's symbols filtered by a case-insensitive
// name substring and capped by top; top <= 0 lists every match.
func (s Service) Symbols(ctx context.Context, root, query string, top int) (analyze.Snapshot, []analyze.Symbol, error) {
	snap, err := s.Snapshot(ctx, root)
	if err != nil {
		return analyze.Snapshot{}, nil, err
	}
	var result []analyze.Symbol
	for _, symbol := range snap.Symbols {
		if query == "" || strings.Contains(strings.ToLower(symbol.Name), strings.ToLower(query)) {
			result = append(result, symbol)
		}
	}
	if top > 0 && len(result) > top {
		result = result[:top]
	}
	return snap, result, nil
}

// Calls returns the snapshot's call edges touching selector by name, with
// depth reserved for future traversal bounds. An empty selector or a
// non-positive depth is a validation error.
func (s Service) Calls(ctx context.Context, root, selector string, depth int) (analyze.Snapshot, []analyze.Edge, error) {
	snap, err := s.Snapshot(ctx, root)
	if err != nil {
		return analyze.Snapshot{}, nil, err
	}
	if selector == "" {
		return snap, nil, errors.New("symbol selector is required")
	}
	ranked := ranking.Rank(snap, repo.ModulePathBytes(snap.Captured["go.mod"]), ranking.Options{})
	match, err := selectCallSymbol(ranked, selector)
	if err != nil {
		return snap, nil, err
	}
	result := selectedCallEdges(snap, selector, match)
	if len(result) == 0 {
		snap.Diagnostics = append(snap.Diagnostics, analyze.Diagnostic{Level: levelInfo, Message: "no matching calls found in analyzed graph"})
		if match == nil {
			if suggestions := retrieval.SuggestSymbols(ranked, selector, 3); len(suggestions) > 0 {
				snap.Diagnostics = append(snap.Diagnostics, analyze.Diagnostic{Level: levelInfo, Message: "try symbol: " + strings.Join(suggestions, ", ")})
			}
		}
	}
	if depth < 1 {
		return snap, nil, errors.New("depth must be positive")
	}
	return snap, result, nil
}

// defaultReviewChangeDays is the history window the composed review report
// summarizes when the caller does not choose one.
const defaultReviewChangeDays = 30

// ReviewOptions controls local report collection and deterministic selection.
// PatternFile is read locally and is never passed to a provider.
type ReviewOptions struct {
	Review   review.Options
	Days     int
	MaxBytes int64
	Patterns string
	Model    review.ModelOptions
}

// Overview derives repository summary counts from one bounded snapshot.
func (s Service) Overview(ctx context.Context, root string) (analyze.Snapshot, scan.OverviewReport, error) {
	snap, err := s.Snapshot(ctx, root)
	if err != nil {
		return analyze.Snapshot{}, scan.OverviewReport{}, err
	}
	return snap, scan.Overview(snap), nil
}

// Graph extracts the structural view over the snapshot's directed evidence
// graph: degree-ranked hubs and strongly connected cycles.
func (s Service) Graph(ctx context.Context, root string, top int) (analyze.Snapshot, scan.GraphReport, error) {
	snap, err := s.Snapshot(ctx, root)
	if err != nil {
		return analyze.Snapshot{}, scan.GraphReport{}, err
	}
	report, err := scan.Graph(ctx, snap, top)
	if err != nil {
		return analyze.Snapshot{}, scan.GraphReport{}, err
	}
	return snap, report, nil
}

// Hygiene inspects git worktree drift, degrading to snapshot-derived counts
// with an explicit note when git evidence is unavailable.
func (s Service) Hygiene(ctx context.Context, root string) (analyze.Snapshot, scan.HygieneReport, error) {
	snap, err := s.Snapshot(ctx, root)
	if err != nil {
		return analyze.Snapshot{}, scan.HygieneReport{}, err
	}
	return snap, scan.Hygiene(ctx, snap.Root, snap), nil
}

// Changes summarizes per-file churn over a bounded git history window,
// degrading to an explicit note when git history is unavailable.
func (s Service) Changes(ctx context.Context, root string, days, top int) (analyze.Snapshot, scan.ChangesReport, error) {
	snap, err := s.Snapshot(ctx, root)
	if err != nil {
		return analyze.Snapshot{}, scan.ChangesReport{}, err
	}
	return snap, scan.ChangesForSnapshot(ctx, snap.Root, snap, days, top, time.Time{}), nil
}

// StructuralDiff builds the symbol-level change overlay over one git
// range. The snapshot supplies the standard evidence envelope; the overlay
// itself comes from parsed hunks and outlined revisions.
func (s Service) StructuralDiff(ctx context.Context, root, rev string, top int) (analyze.Snapshot, scan.DiffReport, error) {
	if err := scan.ValidateDiffRange(rev); err != nil {
		return analyze.Snapshot{}, scan.DiffReport{}, err
	}
	snap, err := s.Snapshot(ctx, root)
	if err != nil {
		return analyze.Snapshot{}, scan.DiffReport{}, err
	}
	report, err := scan.StructuralDiff(ctx, snap.Root, rev, scan.DiffOptions{Top: top})
	if err != nil {
		return analyze.Snapshot{}, scan.DiffReport{}, err
	}
	return snap, report, nil
}

// ReviewReport composes every scan packet into one deterministic audit
// report with a merged read queue. top > 0 caps the queue.
func (s Service) ReviewReport(ctx context.Context, root string, top int) (analyze.Snapshot, review.Report, error) {
	return s.ReviewReportWithOptions(ctx, root, ReviewOptions{Review: review.Options{Top: top}})
}

// ReviewReportWithOptions composes scan packets and then applies local report
// selection. It only calls a configured model scorer after deterministic evidence is assembled.
func (s Service) ReviewReportWithOptions(ctx context.Context, root string, options ReviewOptions) (analyze.Snapshot, review.Report, error) {
	inputs, err := s.collectReviewReport(ctx, root, options)
	if err != nil {
		return analyze.Snapshot{}, review.Report{}, err
	}
	report := inputs.report
	report, err = review.ApplyOptions(report, inputs.options.Review)
	if err != nil {
		return analyze.Snapshot{}, review.Report{}, err
	}
	inputs.options.Model.Prompt = s.deps.Config.ReviewModelPrompt
	inputs.options.Model.JevConfig = s.deps.Config.ReviewJev
	inputs.options.Model.Top = inputs.options.Review.Top
	report, err = inputs.options.Model.Score(ctx, report)
	if err != nil {
		return analyze.Snapshot{}, review.Report{}, err
	}
	return inputs.snapshot, report, nil
}

// ReviewSelectionDocument collects the same deterministic one-shot evidence as
// a report, then emits the local selection preview without model scoring.
func (s Service) ReviewSelectionDocument(ctx context.Context, root string, options ReviewOptions) (analyze.Snapshot, review.SelectionDocument, error) {
	options = normalizeReviewOptions(options)
	if reviewModelConfigured(options.Model) {
		return analyze.Snapshot{}, review.SelectionDocument{}, errors.New("review selection preview requires model options to be empty")
	}
	options.Model = review.ModelOptions{}
	inputs, err := s.collectReviewReport(ctx, root, options)
	if err != nil {
		return analyze.Snapshot{}, review.SelectionDocument{}, err
	}
	document, err := review.NewSelectionDocument(inputs.snapshot.Status, inputs.report, options.Review)
	if err != nil {
		return analyze.Snapshot{}, review.SelectionDocument{}, err
	}
	return inputs.snapshot, document, nil
}

func normalizeReviewOptions(options ReviewOptions) ReviewOptions {
	if options.Days <= 0 {
		options.Days = defaultReviewChangeDays
	}
	return options
}

func reviewModelConfigured(options review.ModelOptions) bool {
	return options.Model != "" || options.BaseURL != "" || options.APIKeyEnv != "" ||
		options.Local || options.Jev || options.NoCache || options.CacheDir != "" || options.ContentHashes != nil
}

type reviewReportInputs struct {
	snapshot analyze.Snapshot
	report   review.Report
	options  ReviewOptions
}

// collectReviewReport owns the one-shot snapshot and scan evidence shared by
// normal reports and deterministic selection previews.
func (s Service) collectReviewReport(ctx context.Context, root string, options ReviewOptions) (reviewReportInputs, error) {
	options = normalizeReviewOptions(options)
	if err := options.Review.Validate(); err != nil {
		return reviewReportInputs{}, err
	}
	snap, err := s.SnapshotWithMaxBytes(ctx, root, options.MaxBytes)
	if err != nil {
		return reviewReportInputs{}, err
	}
	if reviewModelConfigured(options.Model) {
		options.Model.ContentHashes, err = review.CapturedContentHashes(snap)
		if err != nil {
			return reviewReportInputs{}, err
		}
	}
	patterns, err := loadReviewPatterns(options.Patterns)
	if err != nil {
		return reviewReportInputs{}, err
	}
	sources, err := scan.ReviewSources(ctx, snap, scan.ReviewSourceOptions{Patterns: patterns})
	if err != nil {
		return reviewReportInputs{}, err
	}
	hygiene := scan.Hygiene(ctx, snap.Root, snap)
	changes := scan.ChangesForSnapshot(ctx, snap.Root, snap, options.Days, 0, time.Time{})
	paths, err := review.ReportPaths(snap)
	if err != nil {
		return reviewReportInputs{}, err
	}
	report := review.Compose(review.Packets{Root: snap.Root, Overview: scan.Overview(snap), Risks: sources.Risks, Surface: sources.Surface, Effects: sources.Effects, Hygiene: hygiene, Changes: changes, Paths: paths}, 0)
	return reviewReportInputs{snapshot: snap, report: report, options: options}, nil
}

func loadReviewPatterns(path string) (*scan.CustomPatterns, error) {
	if path == "" {
		return nil, nil
	}
	catalog, err := scan.LoadCustomPatternsFile(path)
	if err != nil {
		return nil, err
	}
	return &catalog, nil
}

// Doctor runs one bounded analysis pass and derives the deterministic
// analyzer health report. It performs local checks only.
func (s Service) Doctor(ctx context.Context, root string) (analyze.Snapshot, scan.DoctorReport, error) {
	snap, err := s.Snapshot(ctx, root)
	if err != nil {
		return analyze.Snapshot{}, scan.DoctorReport{}, err
	}
	source, path := config.State()
	return snap, scan.Doctor(ctx, snap.Root, snap, source, path), nil
}

func scoreEffects(report *scan.EffectsReport, snap analyze.Snapshot) {
	ranked := ranking.Rank(snap, repo.ModulePathBytes(snap.Captured["go.mod"]), ranking.Options{})
	scores := make(map[string]int, len(ranked))
	for _, file := range ranked {
		scores[file.Path] = file.Score
	}
	scan.ApplyEffectScores(report, scores)
}
