package app

import (
	"context"
	"fmt"
	"slices"

	"github.com/dotcommander/pan/internal/analyze"
	"github.com/dotcommander/pan/internal/retrieval"
	"github.com/dotcommander/pan/internal/review"
)

// ReviewHTTP compares a committed route inventory with the backend working tree.
func (s Service) ReviewHTTP(ctx context.Context, backend, base string, clientRoots []string) (analyze.Snapshot, retrieval.HTTPReview, error) {
	report := retrieval.HTTPReview{Changes: []retrieval.HTTPRouteChange{}, Findings: []retrieval.HTTPClientFinding{}}
	root, err := canonicalTraceRoot(backend)
	if err != nil {
		return analyze.Snapshot{}, report, fmt.Errorf("resolve backend root: %w", err)
	}
	roots, err := traceClientRoots(root, clientRoots)
	if err != nil {
		return analyze.Snapshot{}, report, err
	}
	if len(roots) == 0 {
		return analyze.Snapshot{}, report, fmt.Errorf("select at least one client root")
	}
	before, commit, err := review.HTTPBase(ctx, root, base, s.deps.Config)
	if err != nil {
		return analyze.Snapshot{}, report, err
	}
	report.BackendRoot, report.BaseCommit = root, commit
	report.BaseAnalysis = before.Status
	report.Scope = "Exact method/path in supported net/http registrations and literal JS/TS fetch. Associations depend on the selected backend. Payloads and deployment routing are outside this review."
	current, err := s.captureTrace(ctx, root)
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
	report.Coverage = append(report.Coverage, retrieval.TraceCoverage{Root: root, State: traceCoverageState(current.Status), Analysis: current.Status})
	clients, coverage, gaps, err := s.captureTraceClients(ctx, roots)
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
