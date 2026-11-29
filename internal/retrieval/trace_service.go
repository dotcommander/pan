package retrieval

import (
	"cmp"
	"context"
	"slices"

	"github.com/dotcommander/pan/internal/analyze"
)

const traceServiceLimit = 10

type TraceServicePath struct {
	Method string     `json:"method"`
	Path   string     `json:"path"`
	Hops   []TraceHop `json:"hops"`
}

type TraceUnresolvedJoin struct {
	Root          string       `json:"root"`
	Request       TraceRequest `json:"request"`
	Reason        string       `json:"reason"`
	BackendRoot   string       `json:"backend_root"`
	Registrations []TraceRoute `json:"registrations,omitempty"`
	Omitted       int          `json:"omitted_registrations,omitempty"`
}

type TraceClientRequests struct {
	Root     string
	Requests []TraceRequest
}

type traceRouteKey struct {
	method string
	path   string
}

// ExtendTraceServices joins transport candidates with exact downstream call paths.
func ExtendTraceServices(ctx context.Context, report *TraceReport, backend string, routes []TraceRoute, clients []TraceClientRequests) error {
	byRoute := make(map[traceRouteKey][]TraceRoute)
	for _, route := range routes {
		key := traceRouteKey{route.Method, route.Path}
		byRoute[key] = append(byRoute[key], route)
	}
	var total, unresolved int
	remaining := traceDeclarationLimit
	for _, client := range clients {
		for _, request := range client.Requests {
			if err := ctx.Err(); err != nil {
				return err
			}
			options := byRoute[traceRouteKey{request.Method, request.Path}]
			reason := "no matching registration in inspected backend"
			switch len(options) {
			case 0:
			case 1:
				route := options[0]
				reason = "matching registration has unresolved handler"
				if route.Handler != nil {
					reason = "matching handler has no resolved path within the trace bounds"
					if tail, ok := report.Paths[*route.Handler]; ok {
						total++
						if len(report.Services) < traceServiceLimit {
							hops := []TraceHop{
								{Root: client.Root, Site: request.Site, Destination: route.Site, DestinationRoot: backend, Kind: "http_candidate", Confidence: "candidate"},
								{Root: backend, Site: route.Site, Destination: *route.Handler, Kind: "route_handler", Confidence: analyze.ConfidenceConfirmed},
							}
							report.Services = append(report.Services, TraceServicePath{Method: request.Method, Path: request.Path, Hops: append(hops, tail...)})
						}
						continue
					}
				}
			default:
				reason = "ambiguous HTTP join: multiple registrations match"
			}
			unresolved++
			if len(report.UnresolvedJoins) == traceServiceLimit {
				continue
			}
			shown := min(len(options), traceReadLimit, remaining)
			remaining -= shown
			report.UnresolvedJoins = append(report.UnresolvedJoins, TraceUnresolvedJoin{
				Root: client.Root, Request: request, BackendRoot: backend, Reason: reason,
				Registrations: options[:shown], Omitted: len(options) - shown,
			})
		}
	}
	slices.SortFunc(report.Gaps, func(a, b TraceGap) int {
		return cmp.Or(cmp.Compare(a.Root, b.Root), cmp.Compare(a.Site.Path, b.Site.Path), cmp.Compare(a.Site.Line, b.Site.Line), cmp.Compare(a.Site.Column, b.Site.Column), cmp.Compare(a.Reason, b.Reason))
	})
	report.Gaps = slices.Compact(report.Gaps)
	for _, section := range []struct {
		name  string
		total int
	}{
		{"services", total},
		{"unresolved_joins", unresolved},
		{"gaps", len(report.Gaps)},
	} {
		if section.total > traceServiceLimit {
			report.Truncations = append(report.Truncations, analyze.Truncation{Field: section.name, Shown: traceServiceLimit, Total: section.total, Reason: "trace output limit"})
		}
	}
	report.Gaps = report.Gaps[:min(len(report.Gaps), traceServiceLimit)]
	return nil
}
