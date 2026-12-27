package retrieval

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/dotcommander/pan/internal/analyze"
	"github.com/dotcommander/pan/internal/ranking"
	"github.com/dotcommander/pan/internal/sys"
)

// SelectCallEdges resolves selector against ranked declarations and returns
// either all touching call edges (callersOnly=false) or incoming callers only.
func SelectCallEdges(snap analyze.Snapshot, selector string, depth int, callersOnly bool) (analyze.Snapshot, []analyze.Edge, error) {
	if selector == "" {
		return snap, nil, errors.New("symbol selector is required")
	}
	if depth < 1 {
		return snap, nil, errors.New("depth must be positive")
	}
	ranked := ranking.Rank(snap, sys.ModulePathBytes(snap.Captured["go.mod"]), ranking.Options{})
	match, err := selectCallSymbol(ranked, selector)
	if err != nil {
		return snap, nil, err
	}
	edges := selectedCallEdges(snap, selector, match)
	if callersOnly {
		name := selector
		if match != nil {
			name = match.Symbol.Name
		}
		incoming := make([]analyze.Edge, 0)
		for _, edge := range edges {
			if (match != nil && edge.CallsSymbol(match.Symbol)) || (edge.Target == nil && edge.To == name) {
				incoming = append(incoming, edge)
			}
		}
		edges = incoming
	}
	if len(edges) == 0 {
		msg := "no matching calls found in analyzed graph"
		if callersOnly {
			msg = "no matching callers found in analyzed graph"
		}
		snap.Diagnostics = append(snap.Diagnostics, analyze.Diagnostic{Level: "info", Message: msg})
		if match == nil {
			if suggestions := SuggestSymbols(ranked, selector, 3); len(suggestions) > 0 {
				snap.Diagnostics = append(snap.Diagnostics, analyze.Diagnostic{Level: "info", Message: "try symbol: " + strings.Join(suggestions, ", ")})
			}
		}
	}
	return snap, edges, nil
}

// ImportGraphEdges returns deterministic import edges optionally filtered by pkg.
func ImportGraphEdges(snap analyze.Snapshot, pkg string) []analyze.Edge {
	out := make([]analyze.Edge, 0)
	for _, edge := range snap.Edges {
		if edge.Kind == "imports" && (pkg == "" || edge.From == pkg || edge.To == pkg) {
			out = append(out, edge)
		}
	}
	slices.SortFunc(out, func(a, b analyze.Edge) int {
		if a.From != b.From {
			return strings.Compare(a.From, b.From)
		}
		return strings.Compare(a.To, b.To)
	})
	return out
}

func selectCallSymbol(ranked []ranking.RankedFile, selector string) (*SymbolMatch, error) {
	matches := Find(ranked, selector, "", "")
	if !strings.HasPrefix(selector, "symbol:") {
		matches = slices.DeleteFunc(matches, func(m SymbolMatch) bool { return m.Basis != BasisExact })
	}
	if len(matches) == 0 {
		return nil, nil
	}
	if len(matches) > 1 {
		handles := make([]string, 0, min(5, len(matches)))
		for _, match := range matches[:min(5, len(matches))] {
			handles = append(handles, match.Handle)
		}
		return nil, fmt.Errorf("ambiguous symbol %q; use a handle: %s", selector, strings.Join(handles, ", "))
	}
	return &matches[0], nil
}

func selectedCallEdges(snap analyze.Snapshot, selector string, match *SymbolMatch) []analyze.Edge {
	var edges []analyze.Edge
	if match == nil {
		for _, edge := range snap.Edges {
			if edge.Kind == "calls" && edge.Target == nil && edge.Confidence == analyze.ConfidenceLexical && (edge.From == selector || edge.To == selector) {
				edges = append(edges, edge)
			}
		}
		return edges
	}
	uniqueName := true
	for _, symbol := range snap.Symbols {
		if symbol.Name == match.Symbol.Name && (symbol.Location != match.Symbol.Location || symbol.Kind != match.Symbol.Kind) {
			uniqueName = false
			break
		}
	}
	for _, edge := range snap.Edges {
		if edge.Kind != "calls" {
			continue
		}
		incoming := edge.CallsSymbol(match.Symbol) || (uniqueName && edge.Target == nil && edge.Confidence == analyze.ConfidenceLexical && edge.To == match.Symbol.Name)
		outgoing := edge.From == match.Symbol.Name && edge.Location.Path == match.File && edge.Location.Line >= match.Symbol.Location.Line &&
			(match.Symbol.EndLine < match.Symbol.Location.Line || edge.Location.Line <= match.Symbol.EndLine)
		if incoming || outgoing {
			edges = append(edges, edge)
		}
	}
	return edges
}
