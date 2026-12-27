// Package review composes deterministic audit reports from scan packets.
// Composition never re-inspects the repository: every input packet is
// already derived by the scan package, so a report is a pure function of
// those packets and runs with no provider, model, or network access.
package review

import (
	"fmt"
	"slices"
	"strings"

	"github.com/dotcommander/pan/internal/scan"
)

// maxReadQueue bounds the read queue even when top is zero (list all).
const maxReadQueue = 100

// ReadItem is one deterministic read recommendation with its rank, content
// identity, score, cull lane, deterministic actionability metadata, and reasons.
type ReadItem struct {
	Rank          int           `json:"rank"`
	EvidenceID    string        `json:"evidence_id"`
	Path          string        `json:"path"`
	Score         int           `json:"score"`
	Lane          string        `json:"lane"`
	Actionability Actionability `json:"actionability,omitempty"`
	Confidence    string        `json:"confidence,omitempty"`
	VerifyCmd     string        `json:"verify_cmd,omitempty"`
	Caveat        string        `json:"caveat,omitempty"`
	Why           []string      `json:"why"`
	ModelVerdict  *ModelVerdict `json:"model_verdict,omitempty"`
}

// Report is the full deterministic audit report: every scan packet plus a
// merged read queue ranking where to start reading. CullLedger is appended
// only when the caller requests a cull pass.
type Report struct {
	Overview     scan.OverviewReport `json:"overview"`
	Risks        scan.RiskReport     `json:"risks"`
	Surface      scan.SurfaceReport  `json:"surface"`
	Effects      scan.EffectsReport  `json:"effects"`
	Hygiene      scan.HygieneReport  `json:"hygiene"`
	Changes      scan.ChangesReport  `json:"changes"`
	ReadQueue    []ReadItem          `json:"read_queue"`
	Rationale    []Rationale         `json:"rationale,omitempty"`
	CullLedger   *CullLedger         `json:"cull_ledger,omitempty"`
	scoringStats *modelScoringStats
}

// readCandidate accumulates ranking signals for one path.
type readCandidate struct {
	path     string
	priority int
	selected bool
	intent   bool
	churn    int
	why      []string
}

// Packets carries the scan packets Compose merges into one report. Every
// packet is already derived by the scan package, so composition is a pure
// function of these values. Root is optional and enables repo-aware VerifyCmd
// derivation using os.OpenRoot manifest checks.
type Packets struct {
	Root         string
	Overview     scan.OverviewReport
	Risks        scan.RiskReport
	Surface      scan.SurfaceReport
	Effects      scan.EffectsReport
	Hygiene      scan.HygieneReport
	Changes      scan.ChangesReport
	Paths        []string
	IncludePaths []string
	IntentPaths  []string
}

// Compose merges the packets into one report and derives the read queue:
// risk-ranked files first, then hygiene drift and churn evidence, merged
// by path with all reasons preserved. top > 0 caps the queue.
func Compose(packets Packets, top int) Report {
	candidates := collectReadCandidates(packets.Risks, packets.Hygiene, packets.Changes, packets.Paths)
	for _, selection := range []struct {
		paths  []string
		reason string
	}{{packets.IncludePaths, "explicit-include"}, {packets.IntentPaths, "intent-match"}} {
		for _, path := range selection.paths {
			entry := candidates[path]
			if entry == nil {
				entry = &readCandidate{path: path}
				candidates[path] = entry
			}
			entry.why = appendUnique(entry.why, selection.reason)
			if selection.reason == "explicit-include" {
				entry.selected = true
			} else {
				entry.intent = true
			}
		}
	}
	return Report{
		Overview:  packets.Overview,
		Risks:     packets.Risks,
		Surface:   packets.Surface,
		Effects:   packets.Effects,
		Hygiene:   packets.Hygiene,
		Changes:   packets.Changes,
		ReadQueue: buildReadQueue(candidates, top, packets.Root),
	}
}

// collectReadCandidates merges risk, hygiene, and churn signals into one
// candidate per path, with all reasons preserved.
func collectReadCandidates(risks scan.RiskReport, hygiene scan.HygieneReport, changes scan.ChangesReport, paths []string) map[string]*readCandidate {
	candidates := map[string]*readCandidate{}
	get := func(path string) *readCandidate {
		entry, ok := candidates[path]
		if !ok {
			entry = &readCandidate{path: path}
			candidates[path] = entry
		}
		return entry
	}
	collectRiskCandidates(risks, get)
	collectHygieneCandidates(hygiene, get)
	collectChurnCandidates(changes, get)
	collectFilesystemCandidates(paths, candidates)
	return candidates
}

func collectFilesystemCandidates(paths []string, candidates map[string]*readCandidate) {
	for _, filePath := range paths {
		if _, exists := candidates[filePath]; !exists {
			candidates[filePath] = &readCandidate{path: filePath, why: []string{"low-signal"}}
		}
	}
}

// collectRiskCandidates adds each risk file's score and lanes.
func collectRiskCandidates(risks scan.RiskReport, get func(string) *readCandidate) {
	for _, risk := range risks.Files {
		entry := get(risk.Path)
		entry.priority += risk.Score
		for _, lane := range risk.Lanes {
			entry.why = appendUnique(entry.why, "risk:"+lane)
		}
	}
}

// collectHygieneCandidates adds hygiene drift weighted by severity.
func collectHygieneCandidates(hygiene scan.HygieneReport, get func(string) *readCandidate) {
	for _, issue := range hygiene.Issues {
		entry := get(issue.Path)
		entry.priority += hygienePriority(issue.Severity)
		entry.why = appendUnique(entry.why, "hygiene:"+issue.ID)
	}
}

// hygienePriority weights one hygiene severity; unknown severities add no
// weight but their reason still surfaces on the row.
func hygienePriority(severity string) int {
	switch severity {
	case "high":
		return 1000
	case "medium":
		return 500
	default:
		return 0
	}
}

// collectChurnCandidates folds post-creation churn, churn profile, fix
// history, concentrated ownership, and aged TODO/FIXME debt into candidates.
// Creation-dominated files receive zero churn priority bonus.
func collectChurnCandidates(changes scan.ChangesReport, get func(string) *readCandidate) {
	if !changes.GitAvailable {
		return
	}
	for _, file := range changes.TopFiles {
		entry := get(file.Path)
		preChurnPriority := entry.priority
		creationDominated := file.ChurnProfile == scan.ChurnProfileCreationDominated || (file.LinesChanged > 0 && file.AfterCreation == 0)
		switch {
		case creationDominated:
			if file.Commits > 0 {
				if file.ChurnProfile == scan.ChurnProfileCreationDominated {
					entry.why = appendUnique(entry.why, "churn_profile:"+scan.ChurnProfileCreationDominated)
				} else {
					entry.why = appendUnique(entry.why, fmt.Sprintf("churn:%d commits in last %d days", file.Commits, changes.Days))
				}
			}
		case file.Commits > 0:
			entry.churn = max(file.AfterCreation, file.Commits)
			pressureBonus := min(file.AfterCreation/scan.ChurnPressureFloor, 5) * 2
			entry.priority += file.Commits + pressureBonus
			entry.why = appendUnique(entry.why, fmt.Sprintf("churn:%d commits in last %d days", file.Commits, changes.Days))
			if file.ChurnProfile != "" && file.ChurnProfile != scan.ChurnProfileStable {
				entry.why = appendUnique(entry.why, "churn_profile:"+file.ChurnProfile)
			}
		}
		if file.FixTouches > 0 {
			entry.priority += 2 * file.FixTouches
			entry.why = appendUnique(entry.why, fmt.Sprintf("history:%d fix touches", file.FixTouches))
		}
		if ownershipRiskEligible(file, preChurnPriority) {
			entry.priority += ownershipPriorityBonus(file)
			entry.why = appendUnique(entry.why, fmt.Sprintf("ownership:%d authors (top %.0f%%)", file.AuthorCount, file.TopAuthorShare*100))
		}
		if file.StaleMarkers > 0 {
			bonus := min(file.StaleMarkers*2, 6)
			if file.OldestMarkerDays >= 365 {
				bonus += 2
			} else {
				bonus++
			}
			if file.FixTouches > 0 {
				bonus++
			}
			entry.priority += bonus
			entry.why = appendUnique(entry.why, fmt.Sprintf("stale-marker:%d (%dd oldest)", file.StaleMarkers, file.OldestMarkerDays))
		}
	}
}

func ownershipRiskEligible(file scan.FileChurn, preChurnPriority int) bool {
	if file.Commits < 3 {
		return false
	}
	concentrated := file.TopAuthorShare >= 0.80 || (file.AuthorCount > 0 && file.AuthorCount <= 2)
	if !concentrated {
		return false
	}
	return file.FixTouches > 0 || file.AfterCreation >= scan.ChurnPressureFloor || preChurnPriority > 0
}

func ownershipPriorityBonus(file scan.FileChurn) int {
	bonus := 0
	switch {
	case file.AuthorCount == 1:
		bonus += 3
	case file.AuthorCount == 2:
		bonus += 2
	}
	if file.AuthorCount > 1 && file.TopAuthorShare >= 0.80 {
		bonus += 3
	}
	switch {
	case file.Commits >= 10:
		bonus += 2
	case file.Commits >= 5:
		bonus++
	}
	return bonus
}

// buildReadQueue ranks the candidates, caps the queue at top (bounded by
// maxReadQueue), derives each row's evidence identity, classifies its cull
// lane, and populates deterministic actionability metadata.
func buildReadQueue(candidates map[string]*readCandidate, top int, root string) []ReadItem {
	queue := make([]readCandidate, 0, len(candidates))
	for _, entry := range candidates {
		queue = append(queue, *entry)
	}
	slices.SortFunc(queue, compareReadCandidates)
	limit := top
	if limit <= 0 || limit > maxReadQueue {
		limit = maxReadQueue
	}
	if len(queue) > limit {
		queue = queue[:limit]
	}
	items := make([]ReadItem, 0, len(queue))
	for i, entry := range queue {
		item := ReadItem{Rank: i + 1, Path: entry.path, Score: entry.priority, Why: entry.why}
		item.EvidenceID = EvidenceIdentity(item)
		items = append(items, item)
	}
	for i, disposition := range CullDispositions(items) {
		items[i].Lane = disposition.Lane
	}
	annotateReadItems(items, root)
	return items
}

// compareReadCandidates orders by priority, then churn, then path so the
// queue is deterministic.
func compareReadCandidates(a, b readCandidate) int {
	if a.selected != b.selected {
		if a.selected {
			return -1
		}
		return 1
	}
	if a.intent != b.intent {
		if a.intent {
			return -1
		}
		return 1
	}
	if a.priority != b.priority {
		return b.priority - a.priority
	}
	if a.churn != b.churn {
		return b.churn - a.churn
	}
	return strings.Compare(a.path, b.path)
}

func appendUnique(values []string, value string) []string {
	if slices.Contains(values, value) {
		return values
	}
	return append(values, value)
}
