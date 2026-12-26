package improve

import (
	"context"
	"fmt"
	"time"

	"github.com/dotcommander/pan/internal/analyze"
	"github.com/dotcommander/pan/internal/codemap"
	"github.com/dotcommander/pan/internal/ranking"
	"github.com/dotcommander/pan/internal/repo"
	"github.com/dotcommander/pan/internal/review"
	"github.com/dotcommander/pan/internal/scan"
)

const providerReviewChangeDays = 30

// unknownVerification marks a verification command that could not be derived
// from a recognized project layout.
const unknownVerification = repo.UnknownVerification

// repoContextBrief is the source-oriented projection used by repo_context
// brief. It keeps command, Git, instruction, map, and ownership evidence
// separate so callers do not mistake it for the audit read queue.
type repoContextBrief struct {
	Action    string                    `json:"action"`
	Boot      repoContextBoot           `json:"boot"`
	Digest    scan.OverviewReport       `json:"digest"`
	Verify    repoContextVerification   `json:"verify"`
	Git       repoContextGitState       `json:"git"`
	Rules     []string                  `json:"rules,omitempty"`
	Map       codemap.Result            `json:"map"`
	Ownership []repoContextOwnershipRow `json:"ownership"`
}

type repoContextBoot struct {
	Root   string         `json:"root"`
	Status analyze.Status `json:"status"`
}

type repoContextVerification = repo.Verification
type repoContextGitState = repo.GitState

// repoContextOwnershipRow reports structural ownership evidence only; it
// does not infer people or teams from paths.
type repoContextOwnershipRow struct {
	Path    string `json:"path"`
	Package string `json:"package,omitempty"`
	Symbols int    `json:"symbols"`
	Score   int    `json:"score"`
	Tag     string `json:"tag,omitempty"`
}

func (r *providerReader) repoContextBrief(ctx context.Context, snap analyze.Snapshot, ranked []ranking.RankedFile, args map[string]any) (any, error) {
	rules, _, err := repo.Instructions(snap.Root, repo.Scope{Exclude: r.excludes()})
	if err != nil {
		return nil, fmt.Errorf("discover repository rules: %w", err)
	}
	rules = providerContextAllowedPaths(rules, r.exclude)
	limit := boundedProviderInt(args, "limit", 12, 1, 40)
	return repoContextBrief{
		Action: "brief",
		Boot:   repoContextBoot{Root: snap.Root, Status: snap.Status},
		Digest: scan.Overview(snap),
		Verify: repo.VerifyCommands(snap.Root),
		Git:    providerContextGitStateFor(ctx, snap.Root),
		Rules:  rules,
		Map: codemap.Build(ranked, codemap.Options{
			Mode:   codemap.ModeEnriched,
			Tokens: boundedProviderInt(args, "tokens", 4096, 512, 8192),
			Root:   snap.Root,
			Edges:  snap.Edges,
		}),
		Ownership: providerContextOwnership(ranked, limit),
	}, nil
}

// repoContextAudit matches the bounded local review-brief projection. The
// provider's filtered snapshot remains the only source for scan evidence.
func (r *providerReader) repoContextAudit(ctx context.Context, snap analyze.Snapshot, args map[string]any) (any, error) {
	limit := boundedProviderInt(args, "limit", 12, 1, 40)
	sources, err := scan.ReviewSources(ctx, snap, scan.ReviewSourceOptions{Limit: limit})
	if err != nil {
		return nil, err
	}
	paths, err := review.ReportPaths(snap)
	if err != nil {
		return nil, err
	}
	hygiene := filterProviderHygiene(scan.Hygiene(ctx, snap.Root, snap), r.exclude)
	changes := filterProviderChanges(scan.Changes(ctx, snap.Root, providerReviewChangeDays, limit, time.Time{}), r.exclude)
	report := review.Compose(review.Packets{
		Overview: scan.Overview(snap),
		Risks:    sources.Risks,
		Surface:  sources.Surface,
		Effects:  sources.Effects,
		Hygiene:  hygiene,
		Changes:  changes,
		Paths:    paths,
	}, limit)
	return map[string]any{
		"action":       "audit",
		"overview":     report.Overview,
		"read_queue":   report.ReadQueue,
		"review_gates": []string{"go test ./...", "go vet ./..."},
		"caveat":       "Deterministic local evidence; inspect ranked files before changing them.",
	}, nil
}

func filterProviderHygiene(hygiene scan.HygieneReport, excluded map[string]bool) scan.HygieneReport {
	hygiene.UntrackedCode = providerContextAllowedPaths(hygiene.UntrackedCode, excluded)
	hygiene.IgnoredSource = providerContextAllowedPaths(hygiene.IgnoredSource, excluded)
	if len(hygiene.Issues) > 0 {
		issues := make([]scan.HygieneIssue, 0, len(hygiene.Issues))
		for _, issue := range hygiene.Issues {
			if !deniedProviderPath(issue.Path) && !isExcludedPath(issue.Path, excluded) {
				issues = append(issues, issue)
			}
		}
		hygiene.Issues = issues
	}
	return hygiene
}

func filterProviderChanges(changes scan.ChangesReport, excluded map[string]bool) scan.ChangesReport {
	if len(changes.TopFiles) > 0 {
		top := make([]scan.FileChurn, 0, len(changes.TopFiles))
		for _, item := range changes.TopFiles {
			if !deniedProviderPath(item.Path) && !isExcludedPath(item.Path, excluded) {
				top = append(top, item)
			}
		}
		changes.TopFiles = top
	}
	return changes
}

func providerContextOwnership(ranked []ranking.RankedFile, limit int) []repoContextOwnershipRow {
	if len(ranked) > limit {
		ranked = ranked[:limit]
	}
	rows := make([]repoContextOwnershipRow, 0, len(ranked))
	for _, file := range ranked {
		rows = append(rows, repoContextOwnershipRow{
			Path:    file.Path,
			Package: file.Package,
			Symbols: len(file.Symbols),
			Score:   file.Score,
			Tag:     file.Tag,
		})
	}
	return rows
}

func providerContextAllowedPaths(paths []string, excluded map[string]bool) []string {
	allowed := make([]string, 0, len(paths))
	for _, path := range paths {
		if !deniedProviderPath(path) && !isExcludedPath(path, excluded) {
			allowed = append(allowed, path)
		}
	}
	return allowed
}

func providerContextGitStateFor(ctx context.Context, root string) repoContextGitState {
	return repo.BriefState(ctx, root, improveOutputLimits(ctx))
}
