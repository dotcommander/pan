package review

import (
	"path"
	"strings"
)

// CullLedgerSchema is stamped on every cull ledger.
const CullLedgerSchema = "pan.cull/v1"

// Deterministic cull lanes. Every read-queue row is classified into exactly
// one lane; production review starts with kept, alternate rows are the next
// targets, and the remaining lanes are separated from the production queue.
const (
	LaneKept          = "kept"
	LaneAlternate     = "alternate"
	LaneDuplicate     = "duplicate-surface"
	LaneNeedsEvidence = "needs-evidence"
	LaneTest          = "test"
	LaneDocs          = "docs"
	LaneGenerated     = "generated"
	LaneLowSignal     = "low-signal"
)

// Cull thresholds: a row needs corroboration from at least keptReasons
// independent signals at or above keptScore to seed production review;
// weaker multi-signal rows stay alternates, single lexical signals route to
// needs-evidence, and duplicate sibling surfaces below the high-risk bypass
// score collapse into duplicate-surface.
const (
	keptScore                    = 20
	keptReasons                  = 2
	alternateScore               = 8
	maxKeptSeeds                 = 24
	highRiskDuplicateBypassScore = 40
)

// Disposition is one row's deterministic cull classification.
type Disposition struct {
	Lane   string
	Reason string
}

// CullEntry is one classified read-queue row in a cull ledger.
type CullEntry struct {
	Rank   int    `json:"rank"`
	Path   string `json:"path"`
	Score  int    `json:"score"`
	Lane   string `json:"lane"`
	Reason string `json:"reason"`
}

// CullLedger separates the read queue into deterministic review lanes with
// per-lane counts. Entries stay bounded because the read queue itself is
// bounded.
type CullLedger struct {
	Schema  string         `json:"schema"`
	Counts  map[string]int `json:"counts"`
	Entries []CullEntry    `json:"entries"`
}

// cullLaneOrder returns the canonical lane order used for counts and
// validation, rebuilt per caller so the package owns no global tables.
func cullLaneOrder() []string {
	return []string{
		LaneKept,
		LaneAlternate,
		LaneDuplicate,
		LaneNeedsEvidence,
		LaneTest,
		LaneDocs,
		LaneGenerated,
		LaneLowSignal,
	}
}

// ValidLane reports whether lane is a canonical cull lane.
func ValidLane(lane string) bool {
	for _, name := range cullLaneOrder() {
		if lane == name {
			return true
		}
	}
	return false
}

// CullDispositions classifies every read-queue row deterministically in rank
// order: path shape first, then surface-key deduplication, corroboration
// thresholds with the 24-seed kept cap, and single-signal lexical routing.
func CullDispositions(items []ReadItem) []Disposition {
	dispositions := make([]Disposition, len(items))
	seenSurfaces := make(map[string]string, len(items))
	keptCount := 0
	for i, item := range items {
		lower := strings.ToLower(strings.ReplaceAll(item.Path, `\`, "/"))
		switch {
		case isGeneratedPath(lower):
			dispositions[i] = Disposition{LaneGenerated, "generated, minified, or derived artifact path"}
			continue
		case isCullTestPath(lower):
			dispositions[i] = Disposition{LaneTest, "test or fixture path separated from the production queue"}
			continue
		case isDocsPath(lower):
			dispositions[i] = Disposition{LaneDocs, "documentation path separated from the production queue"}
			continue
		}

		key := surfaceKey(item)
		if dupOf, isDup := seenSurfaces[key]; isDup && item.Score < highRiskDuplicateBypassScore {
			dispositions[i] = Disposition{LaneDuplicate, "same evidence surface represented by stronger row " + dupOf}
			continue
		}

		reasons := nonTrivialReasons(item.Why)
		switch {
		case item.Score >= keptScore && len(reasons) >= keptReasons:
			seenSurfaces[key] = item.Path
			if keptCount < maxKeptSeeds {
				keptCount++
				dispositions[i] = Disposition{LaneKept, "multi-signal production review seed"}
			} else {
				dispositions[i] = Disposition{LaneAlternate, "strong seed beyond kept cap"}
			}
		case item.Score >= alternateScore:
			if isSingleSignalLexical(reasons) {
				dispositions[i] = Disposition{LaneNeedsEvidence, "single-signal lexical evidence needs corroboration"}
			} else {
				seenSurfaces[key] = item.Path
				dispositions[i] = Disposition{LaneAlternate, "plausible next review target"}
			}
		default:
			dispositions[i] = Disposition{LaneLowSignal, "weak evidence intersection below the alternate threshold"}
		}
	}
	return dispositions
}

// BuildCullLedger classifies the read queue and returns the bounded ledger:
// per-lane counts plus one entry per row in rank order.
func BuildCullLedger(items []ReadItem) *CullLedger {
	dispositions := CullDispositions(items)
	ledger := &CullLedger{Schema: CullLedgerSchema, Counts: map[string]int{}, Entries: make([]CullEntry, 0, len(items))}
	for i, item := range items {
		disposition := dispositions[i]
		ledger.Counts[disposition.Lane]++
		ledger.Entries = append(ledger.Entries, CullEntry{
			Rank:   item.Rank,
			Path:   item.Path,
			Score:  item.Score,
			Lane:   disposition.Lane,
			Reason: disposition.Reason,
		})
	}
	return ledger
}

func surfaceKey(item ReadItem) string {
	clean := path.Clean(strings.ReplaceAll(item.Path, `\`, "/"))
	dir := path.Dir(clean)
	reasons := nonTrivialReasons(item.Why)
	prefixes := make([]string, 0, 2)
	for _, reason := range reasons {
		norm := normalizeSurfaceReason(reason)
		if norm == "" {
			continue
		}
		prefixes = append(prefixes, norm)
		if len(prefixes) == 2 {
			break
		}
	}
	joined := "none"
	if len(prefixes) > 0 {
		joined = strings.Join(prefixes, "+")
	}
	if dir == "." {
		ext := strings.ToLower(path.Ext(clean))
		if ext == "" {
			ext = path.Base(clean)
		}
		return dir + "|" + ext + "|" + joined
	}
	return dir + "|" + joined
}

func nonTrivialReasons(reasons []string) []string {
	out := make([]string, 0, len(reasons))
	for _, reason := range reasons {
		switch reason {
		case "", "low-signal", "doc_only:content_patterns_skipped", "scan:content_truncated", "explicit-include", "intent-match":
			continue
		}
		out = append(out, reason)
	}
	return out
}

func normalizeSurfaceReason(reason string) string {
	switch {
	case strings.HasPrefix(reason, "churn:"):
		return "churn"
	case strings.HasPrefix(reason, "history:"):
		return "history:fix"
	case strings.HasPrefix(reason, "ownership:"):
		return "ownership"
	case strings.HasPrefix(reason, "stale-marker:"):
		return "stale-marker"
	case strings.HasPrefix(reason, "churn_profile:"):
		return reason
	default:
		return reason
	}
}

func isSingleSignalLexical(reasons []string) bool {
	if len(reasons) != 1 {
		return false
	}
	only := reasons[0]
	if !strings.HasPrefix(only, "risk:") {
		return false
	}
	switch only {
	case "risk:architecture", "risk:coupling", "risk:dependency-policy":
		return false
	default:
		return true
	}
}

func isGeneratedPath(lower string) bool {
	return strings.Contains(lower, "/generated/") ||
		strings.Contains(lower, ".gen.") ||
		strings.Contains(lower, ".generated.") ||
		strings.HasSuffix(lower, ".pb.go") ||
		strings.HasSuffix(lower, ".min.js") ||
		strings.HasSuffix(lower, ".bundle.js")
}

func isCullTestPath(lower string) bool {
	return strings.Contains(lower, "/test/") ||
		strings.Contains(lower, "/tests/") ||
		strings.Contains(lower, "/testdata/") ||
		strings.Contains(lower, "/fixtures/") ||
		strings.HasPrefix(lower, "test/") ||
		strings.HasPrefix(lower, "tests/") ||
		strings.HasPrefix(lower, "testdata/") ||
		strings.HasPrefix(lower, "fixtures/") ||
		strings.HasSuffix(lower, "_test.go") ||
		strings.HasSuffix(lower, ".test.ts") ||
		strings.HasSuffix(lower, ".test.tsx") ||
		strings.HasSuffix(lower, ".test.js") ||
		strings.HasSuffix(lower, ".test.jsx") ||
		strings.HasSuffix(lower, ".spec.ts") ||
		strings.HasSuffix(lower, ".spec.tsx") ||
		strings.HasSuffix(lower, ".spec.js") ||
		strings.HasSuffix(lower, ".spec.jsx")
}

func isDocsPath(lower string) bool {
	return strings.HasPrefix(lower, "docs/") ||
		strings.HasPrefix(lower, "doc/") ||
		strings.HasSuffix(lower, ".md") ||
		strings.HasSuffix(lower, ".mdx") ||
		strings.HasSuffix(lower, ".rst")
}
