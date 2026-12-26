package retrieval

import (
	"sort"
	"strings"

	"github.com/dotcommander/pan/internal/ranking"
)

// SuggestSymbols returns up to limit nearby symbol names from ranked when an
// exact lookup misses. Exact handles and blank queries return nil.
func SuggestSymbols(ranked []ranking.RankedFile, query string, limit int) []string {
	query = strings.TrimSpace(query)
	if query == "" || limit <= 0 || strings.HasPrefix(query, "symbol:") {
		return nil
	}
	qLower := strings.ToLower(query)
	qRunes := []rune(qLower)
	bestScore := make(map[string]int)
	for _, rf := range ranked {
		for _, symbol := range rf.Symbols {
			if symbol.Name == "" {
				continue
			}
			if prev, ok := bestScore[symbol.Name]; !ok || rf.Score > prev {
				bestScore[symbol.Name] = rf.Score
			}
		}
	}
	type candidate struct {
		name     string
		distance int
		score    int
	}
	var candidates []candidate
	for name, score := range bestScore {
		nLower := strings.ToLower(name)
		nRunes := []rune(nLower)
		dist := editDistance(qRunes, nRunes)
		maxDist := max(2, min(len(qRunes), len(nRunes))/3)
		contains := len(qRunes) >= 3 && (strings.Contains(nLower, qLower) || strings.Contains(qLower, nLower))
		if dist <= maxDist || contains {
			candidates = append(candidates, candidate{name: name, distance: dist, score: score})
		}
	}
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].distance != candidates[j].distance {
			return candidates[i].distance < candidates[j].distance
		}
		if candidates[i].score != candidates[j].score {
			return candidates[i].score > candidates[j].score
		}
		return candidates[i].name < candidates[j].name
	})
	if len(candidates) > limit {
		candidates = candidates[:limit]
	}
	out := make([]string, len(candidates))
	for i, c := range candidates {
		out[i] = c.name
	}
	return out
}

func editDistance(a, b []rune) int {
	if len(a) == 0 {
		return len(b)
	}
	if len(b) == 0 {
		return len(a)
	}
	prev := make([]int, len(b)+1)
	curr := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i, ra := range a {
		curr[0] = i + 1
		for j, rb := range b {
			cost := 0
			if ra != rb {
				cost = 1
			}
			curr[j+1] = min(prev[j+1]+1, curr[j]+1, prev[j]+cost)
		}
		prev, curr = curr, prev
	}
	return prev[len(b)]
}
