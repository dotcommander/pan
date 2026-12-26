package retrieval

import (
	"slices"
	"strings"
	"testing"

	"github.com/dotcommander/pan/internal/analyze"
	"github.com/dotcommander/pan/internal/ranking"
)

func TestSuggestSymbolsAndMissError(t *testing.T) {
	t.Parallel()
	ranked := []ranking.RankedFile{
		{
			Path:  "internal/cache/cache.go",
			Score: 20,
			Symbols: []analyze.Symbol{
				{Name: "CacheWarm", Kind: "function", Location: analyze.Location{Path: "internal/cache/cache.go", Line: 10}},
				{Name: "CacheStatus", Kind: "function", Location: analyze.Location{Path: "internal/cache/cache.go", Line: 20}},
				{Name: "CacheWarm", Kind: "method", Location: analyze.Location{Path: "internal/cache/cache.go", Line: 30}},
			},
		},
	}

	got := SuggestSymbols(ranked, "CacheWrm", 3)
	if !slices.Equal(got, []string{"CacheWarm"}) {
		t.Fatalf("SuggestSymbols(CacheWrm) = %v, want [CacheWarm]", got)
	}
	if none := SuggestSymbols(ranked, "zzzzzz", 3); len(none) != 0 {
		t.Fatalf("SuggestSymbols(zzzzzz) = %v, want empty", none)
	}
	if handle := SuggestSymbols(ranked, "symbol:a.go::CacheWrm#function@1", 3); len(handle) != 0 {
		t.Fatalf("SuggestSymbols(handle) = %v, want empty", handle)
	}

	_, err := SymbolContext(analyze.Snapshot{}, ranked, "CacheWrm", SymbolOptions{})
	if err == nil || !strings.Contains(err.Error(), "try: CacheWarm") {
		t.Fatalf("SymbolContext miss err = %v, want try: CacheWarm", err)
	}
	_, err = SymbolContext(analyze.Snapshot{}, ranked, "zzzzzz", SymbolOptions{})
	if err == nil || err.Error() != `symbol "zzzzzz" not found` {
		t.Fatalf("SymbolContext unrelated miss err = %v", err)
	}
}
