package retrieval

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"

	"github.com/dotcommander/pan/internal/analyze"
	"github.com/dotcommander/pan/internal/ranking"
)

const maxTraceClientRoots = 8

// TraceMultiRoot captures explicit source roots and assembles one trace report.
func TraceMultiRoot(ctx context.Context, capture func(context.Context, string) (analyze.Snapshot, error), backend, selector, intent string, clientRoots []string) (analyze.Snapshot, TraceReport, error) {
	var result TraceReport
	intent, err := NormalizeTraceIntent(intent)
	if err != nil {
		return analyze.Snapshot{}, result, err
	}
	root, err := CanonicalTraceRoot(backend)
	if err != nil {
		return analyze.Snapshot{}, result, fmt.Errorf("resolve backend root: %w", err)
	}
	roots, err := TraceClientRoots(root, clientRoots)
	if err != nil {
		return analyze.Snapshot{}, result, err
	}
	snap, err := capture(ctx, root)
	if err != nil {
		return snap, result, err
	}
	result, err = TraceCalls(ctx, snap, ranking.Rank(snap, "", ranking.Options{}), selector, intent)
	if err != nil {
		return snap, result, err
	}
	result.Coverage = append(result.Coverage, TraceCoverage{Root: root, State: TraceCoverageState(snap.Status), Analysis: snap.Status})
	var routes []TraceRoute
	if len(roots) > 0 {
		var gaps []TraceGap
		routes, gaps, err = TraceRoutes(ctx, snap)
		if err != nil {
			return snap, result, err
		}
		result.Gaps = append(result.Gaps, gaps...)
	}
	clients, coverage, gaps, err := CaptureTraceClients(ctx, capture, roots)
	if err != nil {
		return snap, result, err
	}
	result.Coverage = append(result.Coverage, coverage...)
	result.Gaps = append(result.Gaps, gaps...)
	if err := ExtendTraceServices(ctx, &result, root, routes, clients); err != nil {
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

// CanonicalTraceRoot resolves a root directory to its symlink-free absolute path.
func CanonicalTraceRoot(name string) (string, error) {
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

// TraceCoverageState classifies a snapshot status as inspected or partial.
func TraceCoverageState(status analyze.Status) string {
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

// TraceClientRoots validates and canonicalizes client roots distinct from root.
func TraceClientRoots(root string, clientRoots []string) (map[string]error, error) {
	roots := make(map[string]error)
	for _, client := range clientRoots {
		name, err := CanonicalTraceRoot(client)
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

// CaptureTraceClients captures and extracts fetch requests from each client root.
func CaptureTraceClients(ctx context.Context, capture func(context.Context, string) (analyze.Snapshot, error), roots map[string]error) ([]TraceClientRequests, []TraceCoverage, []TraceGap, error) {
	var coverages []TraceCoverage
	var allGaps []TraceGap
	var clients []TraceClientRequests
	ordered := make([]string, 0, len(roots))
	for name := range roots {
		ordered = append(ordered, name)
	}
	slices.Sort(ordered)
	for _, name := range ordered {
		if err := ctx.Err(); err != nil {
			return nil, nil, nil, err
		}
		coverage := TraceCoverage{Root: name, State: "unavailable"}
		captureErr := roots[name]
		if captureErr == nil {
			client, err := capture(ctx, name)
			captureErr = err
			if err == nil {
				requests, gaps, err := TraceRequests(ctx, client)
				if err != nil {
					return nil, nil, nil, err
				}
				clients = append(clients, TraceClientRequests{Root: name, Requests: requests})
				allGaps = append(allGaps, gaps...)
				coverage.Analysis = client.Status
				coverage.State = TraceCoverageState(client.Status)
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
