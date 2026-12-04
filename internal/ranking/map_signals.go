package ranking

import (
	"context"
	"slices"
	"strings"
	"unicode"

	"github.com/dotcommander/pan/internal/analyze"
	"github.com/dotcommander/pan/internal/refevidence"
)

const (
	symbolRefsBonusPerRef = 2
	symbolRefsMaxBonus    = 24
)

// ApplySymbolReferenceBonus adds bounded lexical cross-file references for
// exported non-Go names. The contribution remains separately explainable.
func ApplySymbolReferenceBonus(snap analyze.Snapshot, ranked []RankedFile) error {
	return ApplySymbolReferenceBonusContext(context.Background(), snap, ranked)
}

// ApplySymbolReferenceBonusContext propagates cancellation through indexing.
func ApplySymbolReferenceBonusContext(ctx context.Context, snap analyze.Snapshot, ranked []RankedFile) error {
	byName := referenceTargets(ranked)
	if len(byName) == 0 {
		return nil
	}
	removeCommonTargets(byName, len(ranked))
	refs, err := findReferences(ctx, snap, ranked, byName)
	if err != nil {
		return err
	}
	applyReferenceBonuses(ranked, refs)
	sortRanked(ranked)
	return nil
}

type referenceTarget struct{ path string }

func referenceTargets(ranked []RankedFile) map[string][]referenceTarget {
	byName := make(map[string][]referenceTarget)
	for i := range ranked {
		if ranked[i].Language == analyze.LanguageGo {
			continue
		}
		for _, symbol := range ranked[i].Symbols {
			if symbol.Exported && referenceNameOK(symbol.Name) {
				byName[symbol.Name] = append(byName[symbol.Name], referenceTarget{path: ranked[i].Path})
			}
		}
	}
	return byName
}

func removeCommonTargets(byName map[string][]referenceTarget, files int) {
	limit := files * 40 / 100
	if limit < 2 {
		return
	}
	for name, targets := range byName {
		if len(targets) > limit {
			delete(byName, name)
		}
	}
}

func findReferences(ctx context.Context, snap analyze.Snapshot, ranked []RankedFile, byName map[string][]referenceTarget) (map[string]map[string]struct{}, error) {
	files := make([]analyze.File, 0, len(ranked))
	for _, file := range ranked {
		files = append(files, analyze.File{Path: file.Path, Language: file.Language})
	}
	snap.Files = files
	evidence, err := refevidence.New(ctx, snap)
	if err != nil {
		return nil, err
	}
	refs := make(map[string]map[string]struct{})
	for _, file := range ranked {
		words := evidence.UnicodeWords(file.Path)
		for word := range words {
			for _, target := range byName[word] {
				if target.path == file.Path {
					continue
				}
				if refs[target.path] == nil {
					refs[target.path] = make(map[string]struct{})
				}
				refs[target.path][file.Path] = struct{}{}
			}
		}
	}
	return refs, nil
}

func applyReferenceBonuses(ranked []RankedFile, refs map[string]map[string]struct{}) {
	for i := range ranked {
		bonus := len(refs[ranked[i].Path]) * symbolRefsBonusPerRef
		if bonus > symbolRefsMaxBonus {
			bonus = symbolRefsMaxBonus
		}
		if bonus > 0 {
			addComponent(&ranked[i], "symbol_refs", bonus)
		}
	}
}

// ApplyCallEdgeBonus promotes files with bounded call evidence.
func ApplyCallEdgeBonus(ranked []RankedFile, edges []analyze.Edge, threshold int, includeTests bool) {
	targets := edgeTargets(ranked, max(0, threshold))
	callers := edgeCallers(ranked, edges, targets, includeTests)
	applyCallerBonuses(ranked, callers)
	sortRanked(ranked)
}

func edgeTargets(ranked []RankedFile, threshold int) map[string][]int {
	targets := make(map[string][]int)
	for i := range ranked {
		if ranked[i].ImportedBy < threshold {
			continue
		}
		for _, symbol := range ranked[i].Symbols {
			if symbol.Exported {
				targets[symbol.Name] = append(targets[symbol.Name], i)
			}
		}
	}
	return targets
}

func edgeCallers(ranked []RankedFile, edges []analyze.Edge, targets map[string][]int, includeTests bool) []map[string]struct{} {
	callers := make([]map[string]struct{}, len(ranked))
	for _, edge := range edges {
		if edge.Kind != edgeCalls || edge.Confidence != analyze.ConfidenceConfirmed || edge.Target == nil || (!includeTests && strings.HasSuffix(edge.Location.Path, "_test.go")) {
			continue
		}
		for _, index := range targets[edge.To] {
			resolved := false
			for _, symbol := range ranked[index].Symbols {
				if edge.CallsSymbol(symbol) {
					resolved = true
					break
				}
			}
			if !resolved {
				continue
			}
			if callers[index] == nil {
				callers[index] = make(map[string]struct{})
			}
			callers[index][edge.Location.Path] = struct{}{}
		}
	}
	return callers
}

func applyCallerBonuses(ranked []RankedFile, callers []map[string]struct{}) {
	for i := range ranked {
		if count := len(callers[i]); count > 0 {
			existing := ranked[i].Components[ComponentCallers]
			desired := max(existing, min(20, count*2))
			if delta := desired - existing; delta > 0 {
				addComponent(&ranked[i], ComponentCallers, delta)
			}
			if count > ranked[i].CallerCount {
				ranked[i].CallerCount = count
			}
		}
	}
}

func sortRanked(ranked []RankedFile) {
	slices.SortStableFunc(ranked, func(a, b RankedFile) int {
		if a.Score != b.Score {
			return b.Score - a.Score
		}
		return strings.Compare(a.Path, b.Path)
	})
}

func referenceNameOK(name string) bool {
	if len(name) < 4 {
		return false
	}
	for i, r := range name {
		if (i == 0 && r != '_' && !unicode.IsLetter(r)) || (i > 0 && r != '_' && !unicode.IsLetter(r) && !unicode.IsDigit(r)) {
			return false
		}
	}
	return true
}
