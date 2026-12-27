package agent

import (
	"context"
	"errors"

	"github.com/dotcommander/pan/internal/review"
)

// ContextSchema identifies bounded, AST-sliced context packets with proof obligations.
const ContextSchema = "pan.agent-context/v2"

// RedactedSecretMarker is the atomic component marker emitted for secret-risk targets.
const RedactedSecretMarker = "[redacted: secret-risk evidence]"

var (
	// ErrStaleEvidence reports evidence that changed after capture.
	ErrStaleEvidence = errors.New("agent stale evidence")
	// ErrContextBudgetTooSmall reports an envelope that cannot fit.
	ErrContextBudgetTooSmall = errors.New("agent context budget too small")
	// ErrContextBudgetTooLarge reports a requested budget over the protocol cap.
	ErrContextBudgetTooLarge = errors.New("agent context budget too large")
)

// ContextPacket is the bounded evidence context returned to an agent.
type ContextPacket struct {
	Schema      string          `json:"schema"`
	ReportID    string          `json:"report_id"`
	BudgetBytes int             `json:"budget_bytes"`
	UsedBytes   int             `json:"used_bytes"`
	Fingerprint string          `json:"fingerprint"`
	Targets     []ContextTarget `json:"targets"`
	Omissions   []string        `json:"omissions,omitempty"`
}

// ContextComponent carries one bounded slice for a target or neighbor file.
type ContextComponent struct {
	Kind string `json:"kind"`
	Path string `json:"path"`
	Text string `json:"text"`
}

// ContextTarget contains one selected evidence target with its deterministic
// actionability class, proof obligation, slice resolution, and components.
type ContextTarget struct {
	EvidenceID      string                 `json:"evidence_id"`
	Path            string                 `json:"path"`
	Fingerprint     string                 `json:"fingerprint,omitempty"`
	Actionability   review.Actionability   `json:"actionability"`
	Caveat          string                 `json:"caveat,omitempty"`
	ProofObligation review.ProofObligation `json:"proof_obligation"`
	Resolution      string                 `json:"resolution"`
	Components      []ContextComponent     `json:"components"`
	Why             []string               `json:"why,omitempty"`
}

// ContextBuilder builds one bounded context packet.
type ContextBuilder func(context.Context, review.Document, []review.ReadItem, int) (ContextPacket, error)

// SnapshotVerifier confirms a packet still describes the snapshot.
type SnapshotVerifier func(context.Context, review.Document) error
