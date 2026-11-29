package app

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"time"

	"github.com/dotcommander/pan/internal/analyze"
	"github.com/dotcommander/pan/internal/cache"
	"github.com/dotcommander/pan/internal/ranking"
	"github.com/dotcommander/pan/internal/retrieval"
)

const maxTraceClientRoots = 8

// ReviewTrace captures explicit source roots and assembles one review answer.
func (s Service) ReviewTrace(ctx context.Context, backend, selector, intent string, clientRoots []string) (analyze.Snapshot, retrieval.TraceReport, error) {
	var result retrieval.TraceReport
	intent, err := retrieval.NormalizeTraceIntent(intent)
	if err != nil {
		return analyze.Snapshot{}, result, err
	}
	root, err := canonicalTraceRoot(backend)
	if err != nil {
		return analyze.Snapshot{}, result, fmt.Errorf("resolve backend root: %w", err)
	}
	roots, err := traceClientRoots(root, clientRoots)
	if err != nil {
		return analyze.Snapshot{}, result, err
	}
	snap, err := s.captureTrace(ctx, root)
	if err != nil {
		return snap, result, err
	}
	result, err = retrieval.TraceCalls(ctx, snap, ranking.Rank(snap, "", ranking.Options{}), selector, intent)
	if err != nil {
		return snap, result, err
	}
	result.Coverage = append(result.Coverage, retrieval.TraceCoverage{Root: root, State: traceCoverageState(snap.Status), Analysis: snap.Status})
	var routes []retrieval.TraceRoute
	if len(roots) > 0 {
		var gaps []retrieval.TraceGap
		routes, gaps, err = retrieval.TraceRoutes(ctx, snap)
		if err != nil {
			return snap, result, err
		}
		result.Gaps = append(result.Gaps, gaps...)
	}
	clients, coverage, gaps, err := s.captureTraceClients(ctx, roots)
	if err != nil {
		return snap, result, err
	}
	result.Coverage = append(result.Coverage, coverage...)
	result.Gaps = append(result.Gaps, gaps...)
	if err := retrieval.ExtendTraceServices(ctx, &result, root, routes, clients); err != nil {
		return snap, result, err
	}
	for _, item := range result.Coverage {
		if item.State != "inspected" {
			snap.Status.Complete = false
			snap.Status.Limits = append(snap.Status.Limits, "trace capture is incomplete")
			break
		}
	}
	if len(result.Gaps) != 0 || len(result.Truncations) != 0 || len(result.UnresolvedJoins) != 0 {
		snap.Status.Complete = false
		snap.Status.Limits = append(snap.Status.Limits, "trace contains unresolved or bounded evidence")
	}
	result.Scope = "Captured Go declarations and test calls. External dependencies and runtime build selection are outside this trace. HTTP matches are candidates scoped to the selected roots."
	return snap, result, ctx.Err()
}

func canonicalTraceRoot(name string) (string, error) {
	absolute, err := filepath.Abs(name)
	if err != nil {
		return name, err
	}
	resolved, err := filepath.EvalSymlinks(absolute)
	if err != nil {
		return absolute, err
	}
	return resolved, nil
}

func traceCoverageState(status analyze.Status) string {
	if !status.Complete {
		return "partial"
	}
	for _, skip := range status.Skipped {
		if skip != ".git (excluded)" {
			return "partial"
		}
	}
	return "inspected"
}

func (s Service) captureTrace(ctx context.Context, root string) (analyze.Snapshot, error) {
	cfg := s.deps.Config
	snap, err := analyze.Capture(ctx, root, cfg)
	if err != nil {
		return snap, err
	}
	snap.Status.Snapshot = &analyze.SnapshotInfo{
		ID:     cache.SnapshotID(cfg, snap, analyze.ManifestFromSnapshot(snap)),
		Source: "live", Freshness: "verified_at_start", CheckedAt: time.Now().UTC(),
	}
	return snap, nil
}

func traceClientRoots(root string, clientRoots []string) (map[string]error, error) {
	roots := make(map[string]error)
	for _, client := range clientRoots {
		name, err := canonicalTraceRoot(client)
		if name == root {
			return nil, fmt.Errorf("client root equals backend root: %s", name)
		}
		roots[name] = err
		if len(roots) > maxTraceClientRoots {
			return nil, fmt.Errorf("at most %d distinct client roots are allowed", maxTraceClientRoots)
		}
	}
	return roots, nil
}

func (s Service) captureTraceClients(ctx context.Context, roots map[string]error) ([]retrieval.TraceClientRequests, []retrieval.TraceCoverage, []retrieval.TraceGap, error) {
	var coverages []retrieval.TraceCoverage
	var allGaps []retrieval.TraceGap
	var clients []retrieval.TraceClientRequests
	ordered := make([]string, 0, len(roots))
	for name := range roots {
		ordered = append(ordered, name)
	}
	slices.Sort(ordered)
	for _, name := range ordered {
		if err := ctx.Err(); err != nil {
			return nil, nil, nil, err
		}
		coverage := retrieval.TraceCoverage{Root: name, State: "unavailable"}
		captureErr := roots[name]
		if captureErr == nil {
			client, err := s.captureTrace(ctx, name)
			captureErr = err
			if err == nil {
				requests, gaps, err := retrieval.TraceRequests(ctx, client)
				if err != nil {
					return nil, nil, nil, err
				}
				clients = append(clients, retrieval.TraceClientRequests{Root: name, Requests: requests})
				allGaps = append(allGaps, gaps...)
				coverage.Analysis = client.Status
				coverage.State = traceCoverageState(client.Status)
				if len(gaps) > 0 {
					coverage.State = "partial"
				}
			}
		}
		if captureErr != nil {
			coverage.Error = captureErr.Error()
		}
		coverages = append(coverages, coverage)
	}
	return clients, coverages, allGaps, ctx.Err()
}
