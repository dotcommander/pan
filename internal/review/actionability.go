package review

import (
	"errors"
	"path"
	"slices"
	"strings"
)

// Actionability classifies the deterministic next action for a review row.
type Actionability string

const (
	ActionabilityLikelyDefect     Actionability = "likely_defect"
	ActionabilityHighRiskInspect  Actionability = "high_risk_inspect"
	ActionabilityDependencyReview Actionability = "dependency_review"
	ActionabilityHotspot          Actionability = "hotspot"
	ActionabilityInspect          Actionability = "inspect"
	ActionabilityVerifyFirst      Actionability = "verify_first"
)

const proofObligationDomain = "pan.proof-obligation/v1"

// FalsifierOperation identifies one machine-checkable step that can falsify a
// review row's hypothesis.
type FalsifierOperation string

const (
	FalsifierOperationRead      FalsifierOperation = "read"
	FalsifierOperationSearch    FalsifierOperation = "search"
	FalsifierOperationInspect   FalsifierOperation = "inspect"
	FalsifierOperationRunVerify FalsifierOperation = "run-verify"
)

var (
	errUnsupportedActionability = errors.New("review: unsupported actionability")
	errInvalidFalsifier         = errors.New("review: invalid falsifier operands")
)

// Falsifier specifies one typed check to confirm or refute a hypothesis.
type Falsifier struct {
	Operation FalsifierOperation `json:"operation"`
	Path      string             `json:"path,omitempty"`
	Query     string             `json:"query,omitempty"`
	Subject   string             `json:"subject,omitempty"`
	Command   string             `json:"command,omitempty"`
}

// Validate enforces the closed operand contract for each falsifier operation.
func (f Falsifier) Validate() error {
	switch f.Operation {
	case FalsifierOperationRead:
		if safeRelativeTargetPath(f.Path) && f.Query == "" && f.Subject == "" && f.Command == "" {
			return nil
		}
	case FalsifierOperationSearch:
		if f.Query != "" && (f.Path == "" || safeRelativeTargetPath(f.Path)) && f.Subject == "" && f.Command == "" {
			return nil
		}
	case FalsifierOperationInspect:
		if f.Subject != "" && f.Path == "" && f.Query == "" && f.Command == "" {
			return nil
		}
	case FalsifierOperationRunVerify:
		if f.Command != "" && f.Path == "" && f.Query == "" && f.Subject == "" {
			return nil
		}
	}
	return errInvalidFalsifier
}

// ProofObligation binds a deterministic hypothesis, supporting signals, typed
// falsifiers, and promotion gate to one review target.
type ProofObligation struct {
	ID            string      `json:"id"`
	TargetID      string      `json:"target_id"`
	Hypothesis    string      `json:"hypothesis"`
	Support       []string    `json:"support"`
	Falsifiers    []Falsifier `json:"falsifiers"`
	PromotionGate string      `json:"promotion_gate"`
	Verify        []string    `json:"verify"`
}

// ValidActionability reports whether value is a canonical actionability class.
func ValidActionability(value Actionability) bool {
	switch value {
	case ActionabilityLikelyDefect,
		ActionabilityHighRiskInspect,
		ActionabilityDependencyReview,
		ActionabilityHotspot,
		ActionabilityInspect,
		ActionabilityVerifyFirst:
		return true
	default:
		return false
	}
}

// ValidConfidence reports whether value is a canonical confidence level.
func ValidConfidence(value string) bool {
	return value == "high" || value == "medium" || value == "low"
}

// ClassifyActionability derives the deterministic actionability class for one
// read-queue row. Model prose never affects the classification; a failed or
// inconclusive model verdict degrades the row to verify_first.
func ClassifyActionability(item ReadItem) Actionability {
	if item.ModelVerdict != nil && item.ModelVerdict.Status != "success" {
		return ActionabilityVerifyFirst
	}
	lower := strings.ToLower(strings.ReplaceAll(item.Path, `\`, "/"))
	switch item.Lane {
	case LaneGenerated, LaneDocs, LaneTest, LaneLowSignal, LaneNeedsEvidence, LaneDuplicate:
		return ActionabilityVerifyFirst
	}
	if isGeneratedPath(lower) || isDocsPath(lower) || isCullTestPath(lower) {
		return ActionabilityVerifyFirst
	}
	if hasReasonPrefix(item.Why, "risk:dependency-policy") || (isDependencyManifestPath(lower) && item.Score > 0) {
		return ActionabilityDependencyReview
	}
	reasons := nonTrivialReasons(item.Why)
	hasSecurity := slices.Contains(item.Why, "risk:security")
	hasData := slices.Contains(item.Why, "risk:data-integrity")
	hasErr := slices.Contains(item.Why, "risk:error-handling")
	hasAPI := slices.Contains(item.Why, "risk:api-contracts")
	hasLifecycle := slices.Contains(item.Why, "risk:lifecycle-concurrency")
	hasTestRisk := slices.Contains(item.Why, "risk:test-risk")
	hasUntracked := slices.Contains(item.Why, "hygiene:untracked_code")
	hasHistory := hasReasonPrefix(item.Why, "history:") || hasReasonPrefix(item.Why, "churn:") || hasReasonPrefix(item.Why, "churn_profile:")
	hasStale := hasReasonPrefix(item.Why, "stale-marker:")

	if item.Lane == LaneKept && len(reasons) >= 2 &&
		((item.Score >= 30 && hasSecurity && (hasData || hasErr || hasUntracked)) ||
			(item.Score >= 40 && (hasSecurity || hasData || hasErr) && hasHistory)) {
		return ActionabilityLikelyDefect
	}
	if item.Score >= 20 && (hasSecurity || hasData || hasAPI || hasLifecycle || hasTestRisk || hasStale) {
		return ActionabilityHighRiskInspect
	}
	if hasHotspotSignal(item.Why) && !hasSecurity && !hasData && !hasErr {
		return ActionabilityHotspot
	}
	if item.Lane == LaneKept || (item.Lane == LaneAlternate && len(reasons) >= 2) {
		return ActionabilityInspect
	}
	return ActionabilityVerifyFirst
}

// ClassifyConfidence computes a deterministic confidence tier from lane and
// corroboration counts.
func ClassifyConfidence(item ReadItem) string {
	if item.ModelVerdict != nil && item.ModelVerdict.Status != "success" {
		return "low"
	}
	switch item.Lane {
	case LaneGenerated, LaneDocs, LaneTest, LaneLowSignal, LaneNeedsEvidence, LaneDuplicate:
		return "low"
	}
	reasons := nonTrivialReasons(item.Why)
	if item.Lane == LaneKept && len(reasons) >= 3 && item.Score >= 30 {
		return "high"
	}
	if item.Lane == LaneKept || (item.Lane == LaneAlternate && len(reasons) >= 2) || item.Score >= 20 {
		return "medium"
	}
	return "low"
}

// ClassifyCaveat attaches a deterministic caution when context requires extra
// verification before promoting a finding.
func ClassifyCaveat(item ReadItem) string {
	if item.ModelVerdict != nil && item.ModelVerdict.Status != "success" {
		return "model scoring failed; deterministic fallback evidence retained"
	}
	switch item.Lane {
	case LaneNeedsEvidence:
		return "single-signal lexical evidence needs corroboration"
	case LaneDuplicate:
		return "duplicate evidence surface; inspect stronger sibling first"
	case LaneLowSignal:
		return "low-signal row retained for completeness"
	}
	return ""
}

// BuildProofObligation derives a deterministic, model-independent proof
// contract for one read-queue row.
func BuildProofObligation(item ReadItem) (ProofObligation, error) {
	projected := item
	projected.ModelVerdict = nil
	action := ClassifyActionability(projected)
	if !ValidActionability(action) {
		return ProofObligation{}, errUnsupportedActionability
	}
	support := nonTrivialReasons(item.Why)
	if support == nil {
		support = []string{}
	}
	obligation := ProofObligation{
		TargetID: item.EvidenceID,
		Support:  support,
		Verify:   []string{},
	}
	readTarget := Falsifier{Operation: FalsifierOperationRead, Path: item.Path}
	switch action {
	case ActionabilityLikelyDefect:
		obligation.Hypothesis = "Likely-defect hypothesis"
		obligation.Falsifiers = []Falsifier{readTarget, {Operation: FalsifierOperationInspect, Subject: "callers_or_witness"}}
		obligation.PromotionGate = "Source witness plus caller, focused test, or runtime witness"
	case ActionabilityHighRiskInspect:
		obligation.Hypothesis = "Invariant-risk hypothesis"
		obligation.Falsifiers = []Falsifier{readTarget, {Operation: FalsifierOperationInspect, Subject: "invariant_or_runtime_witness"}}
		obligation.PromotionGate = "Invariant-specific test or runtime witness"
	case ActionabilityDependencyReview:
		obligation.Hypothesis = "Dependency-policy hypothesis"
		obligation.Falsifiers = []Falsifier{readTarget, {Operation: FalsifierOperationSearch, Query: "(replace|override|resolution)"}, {Operation: FalsifierOperationInspect, Subject: "replacement_policy"}}
		obligation.PromotionGate = "Manifest and replacement-policy inspection"
	case ActionabilityHotspot:
		obligation.Hypothesis = "Hotspot-not-defect hypothesis"
		obligation.Falsifiers = []Falsifier{readTarget, {Operation: FalsifierOperationInspect, Subject: "callers"}, {Operation: FalsifierOperationInspect, Subject: "ownership_or_blast_radius"}}
		obligation.PromotionGate = "Caller, ownership, or blast-radius confirmation; never defect promotion"
	case ActionabilityVerifyFirst:
		obligation.Hypothesis = "Classification-first hypothesis"
		obligation.Falsifiers = []Falsifier{readTarget, {Operation: FalsifierOperationSearch, Query: path.Base(item.Path)}, {Operation: FalsifierOperationInspect, Subject: "row_context"}}
		obligation.PromotionGate = "Classify fixture, generated, documentation, or model-error context before promotion"
	case ActionabilityInspect:
		obligation.Hypothesis = "Corroboration-required hypothesis"
		obligation.Falsifiers = []Falsifier{readTarget, {Operation: FalsifierOperationInspect, Subject: "structural_or_history_edge"}}
		obligation.PromotionGate = "Live source plus one corroborating structural or history edge"
	}
	if item.VerifyCmd != "" {
		obligation.Verify = []string{item.VerifyCmd}
		obligation.Falsifiers = append(obligation.Falsifiers, Falsifier{Operation: FalsifierOperationRunVerify, Command: item.VerifyCmd})
	}
	lower := strings.ToLower(strings.ReplaceAll(item.Path, `\`, "/"))
	if isCullTestPath(lower) || isGeneratedPath(lower) || isDocsPath(lower) {
		obligation.PromotionGate += "; Production source or runtime witness required before promotion"
		obligation.Falsifiers = append(obligation.Falsifiers, Falsifier{Operation: FalsifierOperationInspect, Subject: "production_witness"})
	}
	for _, falsifier := range obligation.Falsifiers {
		if err := falsifier.Validate(); err != nil {
			return ProofObligation{}, err
		}
	}
	obligation.ID = sha256Identity(proofObligationDomain, struct {
		EvidenceID string      `json:"evidence_id"`
		TargetID   string      `json:"target_id"`
		Hypothesis string      `json:"hypothesis"`
		Support    []string    `json:"support"`
		Falsifiers []Falsifier `json:"falsifiers"`
		Gate       string      `json:"promotion_gate"`
		Verify     []string    `json:"verify"`
	}{item.EvidenceID, obligation.TargetID, obligation.Hypothesis, obligation.Support, obligation.Falsifiers, obligation.PromotionGate, obligation.Verify})
	return obligation, nil
}

func annotateReadItems(items []ReadItem, root string) {
	for i := range items {
		items[i].Actionability = ClassifyActionability(items[i])
		items[i].Confidence = ClassifyConfidence(items[i])
		items[i].Caveat = ClassifyCaveat(items[i])
		if root != "" {
			items[i].VerifyCmd = VerifyCmdForPath(root, items[i].Path)
		}
	}
}

func hasReasonPrefix(reasons []string, prefix string) bool {
	for _, reason := range reasons {
		if strings.HasPrefix(reason, prefix) {
			return true
		}
	}
	return false
}

func hasHotspotSignal(reasons []string) bool {
	return slices.Contains(reasons, "risk:architecture") ||
		slices.Contains(reasons, "risk:coupling") ||
		hasReasonPrefix(reasons, "ownership:") ||
		slices.Contains(reasons, "churn_profile:recurring-fixes") ||
		slices.Contains(reasons, "churn_profile:reworked") ||
		hasReasonPrefix(reasons, "churn:")
}

func isDependencyManifestPath(lower string) bool {
	switch path.Base(lower) {
	case "go.mod", "package.json", "composer.json", "pyproject.toml", "requirements.txt", "requirements.in":
		return true
	default:
		return false
	}
}

func safeRelativeTargetPath(rel string) bool {
	if rel == "" || strings.ContainsRune(rel, '\x00') || strings.HasPrefix(rel, "/") {
		return false
	}
	if strings.Contains(rel, `\`) {
		return false
	}
	clean := path.Clean(rel)
	return clean != "." && clean != ".." && !strings.HasPrefix(clean, "../")
}
