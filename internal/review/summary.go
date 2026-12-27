package review

import (
	"fmt"
	"strings"
)

// SummarySchema identifies the compact deterministic report projection.
const SummarySchema = "pan.review-summary/v1"

// SummaryTopK is the fixed window used for top-K score saturation reporting.
const SummaryTopK = 15

// RankingHealth reports top-K score diversity so flat/saturated rankings
// remain visible during triage and evaluation.
type RankingHealth struct {
	TopK               int     `json:"top_k"`
	Slots              int     `json:"slots"`
	DistinctTopKScores int     `json:"distinct_top_k_scores"`
	Saturation         float64 `json:"saturation"`
}

// Summary is a privacy-minimal report format for triage and evaluation.
type Summary struct {
	Schema        string         `json:"schema"`
	ReadQueue     int            `json:"read_queue"`
	LaneCounts    map[string]int `json:"lane_counts"`
	Top           []Rationale    `json:"top"`
	RankingHealth RankingHealth  `json:"ranking_health"`
}

// NewSummary projects the report into a compact deterministic format.
func NewSummary(report Report) Summary {
	counts := make(map[string]int)
	scores := make([]int, len(report.ReadQueue))
	for i, item := range report.ReadQueue {
		counts[item.Lane]++
		scores[i] = item.Score
	}
	top := report.Rationale
	if len(top) == 0 {
		top = rationale(report.ReadQueue, min(len(report.ReadQueue), 5))
	}
	return Summary{
		Schema:        SummarySchema,
		ReadQueue:     len(report.ReadQueue),
		LaneCounts:    counts,
		Top:           top,
		RankingHealth: scoreHealthForTopK(scores, SummaryTopK),
	}
}

func scoreHealthForTopK(scores []int, topK int) RankingHealth {
	health := RankingHealth{TopK: topK}
	if topK > len(scores) {
		topK = len(scores)
	}
	seen := make(map[int]struct{}, topK)
	for _, score := range scores[:topK] {
		health.Slots++
		seen[score] = struct{}{}
	}
	health.DistinctTopKScores = len(seen)
	if health.Slots == 0 {
		health.Saturation = 1
	} else {
		health.Saturation = 1 - float64(health.DistinctTopKScores)/float64(health.Slots)
	}
	return health
}

// RenderSummary renders the compact report as deterministic Markdown.
func RenderSummary(root string, report Report) string {
	summary := NewSummary(report)
	var b strings.Builder
	fmt.Fprintf(&b, "# Pan Review Summary\n\n- Repository: `%s`\n- Read queue: `%d`\n- Ranking health (top-%d): slots `%d`, distinct scores `%d`, saturation `%.2f`\n- Scoring: deterministic\n\n",
		cleanSummaryCell(root),
		summary.ReadQueue,
		summary.RankingHealth.TopK,
		summary.RankingHealth.Slots,
		summary.RankingHealth.DistinctTopKScores,
		summary.RankingHealth.Saturation,
	)
	if len(summary.Top) == 0 {
		b.WriteString("No rows scored above the review threshold.\n")
		return b.String()
	}
	b.WriteString("| rank | file | score | lane | why |\n| ---: | --- | ---: | --- | --- |\n")
	for _, item := range summary.Top {
		fmt.Fprintf(&b, "| %d | `%s` | %d | %s | %s |\n", item.Rank, cleanSummaryCell(item.Path), item.Score, item.Lane, cleanSummaryCell(strings.Join(item.Why, ", ")))
	}
	return b.String()
}

func cleanSummaryCell(value string) string {
	return strings.ReplaceAll(value, "`", "'")
}
