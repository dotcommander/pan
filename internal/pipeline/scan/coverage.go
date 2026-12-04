package scan

import (
	"path/filepath"
	"sort"
	"strings"

	"github.com/dotcommander/pan/internal/pipeline/spec"

	"github.com/dotcommander/pan/internal/ranking"
)

// countableGoSource reports whether rel is a Go source file that counts toward
// coverage: a .go file that is neither a test file nor a utility file.
func countableGoSource(rel string) bool {
	return strings.HasSuffix(rel, ".go") &&
		!strings.HasSuffix(rel, "_test.go")
}

// oversizedGoFiles returns repo-relative non-test .go source files that exceed
// maxFileSize and are absent from ranked — i.e. files Pan dropped at its
// size gate. computeCoverage folds these into the total + missing sets so a
// size-skipped source file is never silently counted as fully covered.
func oversizedGoFiles(root string, maxFileSize int, ranked []ranking.GoRankedFile, view *ranking.GoSource) []string {
	inRanked := make(map[string]bool, len(ranked))
	for _, rf := range ranked {
		inRanked[relPath(root, rf.Path)] = true
	}
	var skipped []string
	for _, rel := range view.Paths() {
		if !countableGoSource(rel) || inRanked[rel] {
			continue
		}
		if size, ok := view.FileSize(rel); ok && size > int64(maxFileSize) {
			skipped = append(skipped, rel)
		}
	}
	return skipped
}

// computeCoverage counts how many Go source files (non-test) are represented
// across all phase.Files entries versus the total Pan-walked set.
// Uses the ranked list as the single authoritative source — no second filesystem walk.
func computeCoverage(ranked []ranking.GoRankedFile, phases []spec.Phase, root string, maxFileSize int, view *ranking.GoSource) *spec.Coverage {
	total := coverageTotalSet(ranked, root, maxFileSize, view)
	represented := coverageRepresentedSet(phases, root, total, view)

	// Missing = total − represented, sorted for determinism.
	missing := make([]string, 0, len(total)-len(represented))
	for rel := range total {
		if !represented[rel] {
			missing = append(missing, rel)
		}
	}
	sort.Strings(missing)

	return &spec.Coverage{
		Represented: len(represented),
		Total:       len(total),
		Missing:     missing,
	}
}

// coverageTotalSet builds the denominator: every countable Go source file in
// the ranked walk, plus source files ranking dropped for exceeding the size
// cap so they surface as missing instead of vanishing.
func coverageTotalSet(ranked []ranking.GoRankedFile, root string, maxFileSize int, view *ranking.GoSource) map[string]bool {
	total := make(map[string]bool, len(ranked))
	for _, rf := range ranked {
		rel := relPath(root, rf.Path)
		if !countableGoSource(rel) {
			continue
		}
		total[rel] = true
	}
	for _, rel := range oversizedGoFiles(root, maxFileSize, ranked, view) {
		total[rel] = true
	}
	return total
}

// coverageRepresentedSet builds the numerator: the union of all phase.Files
// entries, resolving globs, restricted to files in the total set.
func coverageRepresentedSet(phases []spec.Phase, root string, total map[string]bool, view *ranking.GoSource) map[string]bool {
	represented := make(map[string]bool)
	for _, phase := range phases {
		for _, entry := range phase.Files {
			markRepresented(represented, total, root, entry, view)
		}
	}
	return represented
}

// markRepresented marks one phase.Files entry into the represented set: a
// literal path when it belongs to the total set, or every total-set match of
// a glob pattern.
func markRepresented(represented, total map[string]bool, root, entry string, view *ranking.GoSource) {
	if strings.ContainsAny(entry, "*?[") {
		markGlobMatches(represented, total, root, entry, view)
		return
	}
	if total[entry] {
		represented[entry] = true
	}
}

// markGlobMatches expands one glob pattern relative to root and marks the
// matches that belong to the total set.
func markGlobMatches(represented, total map[string]bool, root, entry string, view *ranking.GoSource) {
	matches, err := view.Glob(filepath.Join(root, entry))
	if err != nil {
		return
	}
	for _, abs := range matches {
		if rel := relPath(root, abs); total[rel] {
			represented[rel] = true
		}
	}
}
