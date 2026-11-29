package retrieval

import (
	"cmp"
	"context"
	"slices"

	"github.com/dotcommander/pan/internal/analyze"
)

const (
	maxHTTPReviewRows   = 50
	maxHTTPAlternatives = 8
)

type HTTPRouteChange struct {
	Kind   string      `json:"kind"`
	Before *TraceRoute `json:"before,omitempty"`
	After  *TraceRoute `json:"after,omitempty"`
}

type HTTPClientFinding struct {
	Root    string       `json:"root"`
	Request TraceRequest `json:"request"`
	Kind    string       `json:"kind"`
	Before  []TraceRoute `json:"before,omitempty"`
	After   []TraceRoute `json:"after,omitempty"`
	Omitted int          `json:"omitted_registrations,omitempty"`
}

type HTTPReview struct {
	BackendRoot  string               `json:"backend_root"`
	BaseCommit   string               `json:"base_commit"`
	Scope        string               `json:"scope"`
	BaseAnalysis analyze.Status       `json:"base_analysis"`
	Coverage     []TraceCoverage      `json:"coverage"`
	Changes      []HTTPRouteChange    `json:"changes"`
	Findings     []HTTPClientFinding  `json:"findings"`
	Gaps         []TraceGap           `json:"gaps,omitempty"`
	Truncations  []analyze.Truncation `json:"truncations,omitempty"`
}

func CompareHTTPRoutes(ctx context.Context, report *HTTPReview, before, after []TraceRoute, clients []TraceClientRequests) error {
	old, current := indexHTTPRoutes(before), indexHTTPRoutes(after)
	removed, added := uniqueHTTPRouteDeltas(old, current), uniqueHTTPRouteDeltas(current, old)
	next := httpRouteReplacements(removed, added)
	replaced := make(map[traceRouteKey]bool, len(next))
	for _, route := range removed {
		if candidate, ok := next[httpKey(route)]; ok {
			report.Changes = append(report.Changes, HTTPRouteChange{Kind: "candidate_replacement", Before: &route, After: &candidate})
			replaced[httpKey(candidate)] = true
		} else {
			report.Changes = append(report.Changes, HTTPRouteChange{Kind: "removed_from_observed_source", Before: &route})
		}
	}
	for _, route := range added {
		if !replaced[httpKey(route)] {
			report.Changes = append(report.Changes, HTTPRouteChange{Kind: "added_in_observed_source", After: &route})
		}
	}
	byPath := make(map[string][]TraceRoute)
	for _, route := range after {
		byPath[route.Path] = append(byPath[route.Path], route)
	}
	var findings int
	for _, client := range clients {
		for _, request := range client.Requests {
			if err := ctx.Err(); err != nil {
				return err
			}
			key := traceRouteKey{method: request.Method, path: request.Path}
			left, right := old[key], current[key]
			var kind string
			switch {
			case len(left) > 1 || len(right) > 1:
				kind = "ambiguous_exact_match"
			case len(right) == 1:
				continue
			case len(left) == 1:
				kind = "lost_observed_match"
				if candidate, ok := next[key]; ok {
					right = []TraceRoute{candidate}
				} else {
					right = byPath[request.Path]
				}
			case len(byPath[request.Path]) > 0:
				kind, right = "method_mismatch_in_observed_source", byPath[request.Path]
			default:
				kind = "unmatched_in_observed_source"
			}
			findings++
			if len(report.Findings) == maxHTTPReviewRows {
				continue
			}
			keepLeft, keepRight := min(len(left), maxHTTPAlternatives), min(len(right), maxHTTPAlternatives)
			report.Findings = append(report.Findings, HTTPClientFinding{
				Root: client.Root, Request: request, Kind: kind, Before: left[:keepLeft], After: right[:keepRight],
				Omitted: len(left) + len(right) - keepLeft - keepRight,
			})
		}
	}
	slices.SortFunc(report.Gaps, func(a, b TraceGap) int {
		return cmp.Or(cmp.Compare(a.Root, b.Root), cmp.Compare(a.Site.Path, b.Site.Path), cmp.Compare(a.Site.Line, b.Site.Line),
			cmp.Compare(a.Site.Column, b.Site.Column), cmp.Compare(a.Reason, b.Reason))
	})
	report.Gaps = slices.Compact(report.Gaps)
	for _, section := range []struct {
		field string
		total int
	}{{"changes", len(report.Changes)}, {"findings", findings}, {"gaps", len(report.Gaps)}} {
		if section.total > maxHTTPReviewRows {
			report.Truncations = append(report.Truncations, analyze.Truncation{
				Field: section.field, Shown: maxHTTPReviewRows, Total: section.total, Reason: "HTTP review output limit",
			})
		}
	}
	report.Changes = report.Changes[:min(len(report.Changes), maxHTTPReviewRows)]
	report.Gaps = report.Gaps[:min(len(report.Gaps), maxHTTPReviewRows)]
	return ctx.Err()
}

func httpKey(route TraceRoute) traceRouteKey {
	return traceRouteKey{method: route.Method, path: route.Path}
}

func indexHTTPRoutes(routes []TraceRoute) map[traceRouteKey][]TraceRoute {
	index := make(map[traceRouteKey][]TraceRoute)
	for _, route := range routes {
		key := httpKey(route)
		index[key] = append(index[key], route)
	}
	return index
}

func uniqueHTTPRouteDeltas(from, to map[traceRouteKey][]TraceRoute) []TraceRoute {
	var routes []TraceRoute
	for key, candidates := range from {
		if len(candidates) == 1 && len(to[key]) == 0 {
			routes = append(routes, candidates[0])
		}
	}
	slices.SortFunc(routes, func(a, b TraceRoute) int {
		return cmp.Or(cmp.Compare(a.Path, b.Path), cmp.Compare(a.Method, b.Method))
	})
	return routes
}

func httpRouteReplacements(before, after []TraceRoute) map[traceRouteKey]TraceRoute {
	index := func(routes []TraceRoute) map[string][]TraceRoute {
		out := make(map[string][]TraceRoute)
		for _, route := range routes {
			if route.HandlerID != "" {
				out[route.HandlerID] = append(out[route.HandlerID], route)
			}
		}
		return out
	}
	replacements := make(map[traceRouteKey]TraceRoute)
	old, current := index(before), index(after)
	for handler, routes := range old {
		if next := current[handler]; len(routes) == 1 && len(next) == 1 {
			replacements[httpKey(routes[0])] = next[0]
		}
	}
	return replacements
}
