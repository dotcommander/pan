package codemap

import (
	"github.com/dotcommander/pan/internal/analyze"
)

// SymbolFamilies returns a compact count of symbol kinds in a file. It is
// intentionally brief-only evidence: the full symbol list remains available
// from context map and symbol queries.
func SymbolFamilies(symbols []analyze.Symbol) map[string]int {
	out := make(map[string]int)
	for _, symbol := range symbols {
		kind := symbol.Kind
		if kind == "" {
			kind = "unknown"
		}
		out[kind]++
	}
	return out
}
