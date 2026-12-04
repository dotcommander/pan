package retrieval

import (
	"math"
	"slices"
)

func scoreEvalCase(c EvalCase, packet TaskReport) EvalResult {
	r := EvalResult{CaseID: c.ID, Classification: c.Classification, Category: c.Category, TokenBudget: c.TokenBudget, PathInclusion: map[string]bool{}, SymbolInclusion: map[string]bool{}, Truncations: slices.Clone(packet.Truncations)}
	for _, target := range packet.Targets {
		r.SelectedPaths = append(r.SelectedPaths, target.Path)
		for _, symbol := range target.Symbols {
			r.SelectedSymbols = append(r.SelectedSymbols, symbol.Name)
		}
	}
	first := 0
	for _, want := range c.ExpectedPaths {
		idx := slices.Index(r.SelectedPaths, want)
		r.PathInclusion[want] = idx >= 0
		if idx >= 0 && (first == 0 || idx+1 < first) {
			first = idx + 1
		}
	}
	for _, want := range c.ExpectedSymbols {
		idx := slices.Index(r.SelectedSymbols, want)
		r.SymbolInclusion[want] = idx >= 0
		if idx >= 0 && (first == 0 || idx+1 < first) {
			first = idx + 1
		}
	}
	if first > 0 {
		r.ReciprocalRank = 1 / float64(first)
	}
	r.NDCGAt10 = caseNDCG(c, packet)
	r.TopFive = scoreTopFive(c, packet.Targets)
	return r
}

// caseNDCG scores packet target ordering with binary relevance and a
// logarithmic position discount over the first ten targets, so orderings
// MRR cannot distinguish (multiple expected targets) still move the score.
// A target is relevant when it covers an expected path or expected symbol.
func caseNDCG(c EvalCase, packet TaskReport) float64 {
	relevant := make(map[int]bool)
	for idx, target := range packet.Targets {
		for _, want := range c.ExpectedPaths {
			if target.Path == want {
				relevant[idx] = true
			}
		}
		for _, want := range c.ExpectedSymbols {
			for _, symbol := range target.Symbols {
				if symbol.Name == want {
					relevant[idx] = true
				}
			}
		}
	}
	if len(relevant) == 0 {
		return 0
	}
	dcg := 0.0
	for idx := range packet.Targets {
		if relevant[idx] && idx < 10 {
			dcg += 1 / math.Log2(float64(idx+2))
		}
	}
	idcg := 0.0
	for i := range min(len(relevant), 10) {
		idcg += 1 / math.Log2(float64(i+2))
	}
	return dcg / idcg
}
