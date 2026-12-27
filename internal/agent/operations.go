package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/dotcommander/pan/internal/eval"
	"github.com/dotcommander/pan/internal/review"
)

// MaxRequestBytes bounds one NDJSON request line and the maximum context packet budget.
const MaxRequestBytes = 1 << 20

// OutcomeWriter records one validated feedback label when --outcomes is configured.
type OutcomeWriter func(context.Context, eval.OutcomeRecord) error

var (
	errTargetNotFound   = errors.New("target not found")
	errFeedbackDisabled = errors.New("feedback ledger disabled; pass --outcomes PATH")
)

type QueryParams struct {
	TargetIDs []string `json:"target_ids,omitempty"`
	Focus     string   `json:"focus,omitempty"`
	Limit     *int     `json:"limit,omitempty"`
}

type ContextParams struct {
	TargetIDs   []string `json:"target_ids,omitempty"`
	Focus       string   `json:"focus,omitempty"`
	BudgetBytes int      `json:"budget_bytes"`
}

type FeedbackParams struct {
	ReportID    string `json:"report_id"`
	EvidenceID  string `json:"evidence_id"`
	Verdict     string `json:"verdict"`
	FilesOpened int    `json:"files_opened"`
	ToolCalls   int    `json:"tool_calls"`
	ReviewMS    int    `json:"review_ms"`
}

func selectRows(queue []review.ReadItem, targetIDs []string, focus string, limitPtr *int) ([]review.ReadItem, error) {
	limit := len(queue)
	if limitPtr != nil {
		if *limitPtr < 1 || *limitPtr > 100 {
			return nil, errors.New("limit must be between 1 and 100")
		}
		limit = *limitPtr
	}
	ids := make(map[string]bool, len(targetIDs))
	for _, id := range targetIDs {
		if id == "" {
			return nil, errTargetNotFound
		}
		ids[id] = true
	}
	for id := range ids {
		found := false
		for _, row := range queue {
			if row.EvidenceID == id {
				found = true
				break
			}
		}
		if !found {
			return nil, errTargetNotFound
		}
	}
	needle := strings.ToLower(strings.TrimSpace(focus))
	result := make([]review.ReadItem, 0, min(limit, len(queue)))
	for _, row := range queue {
		match := (len(ids) == 0 && needle == "") ||
			ids[row.EvidenceID] ||
			(needle != "" && strings.Contains(strings.ToLower(row.Path+" "+strings.Join(row.Why, " ")), needle))
		if match {
			result = append(result, row)
			if len(result) == limit {
				break
			}
		}
	}
	return result, nil
}

func decodeStrictObject(raw json.RawMessage, dst any) error {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return errors.New("params object required")
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	return nil
}

func buildFeedbackRecord(doc review.Document, p FeedbackParams) (eval.OutcomeRecord, error) {
	if p.ReportID == "" || p.EvidenceID == "" {
		return eval.OutcomeRecord{}, errors.New("report_id and evidence_id are required")
	}
	if p.Verdict != eval.VerdictConfirmed && p.Verdict != eval.VerdictRefuted && p.Verdict != eval.VerdictUnknown && p.Verdict != eval.VerdictSkipped {
		return eval.OutcomeRecord{}, errors.New("invalid verdict")
	}
	if p.FilesOpened < 0 || p.ToolCalls < 0 || p.ReviewMS < 0 {
		return eval.OutcomeRecord{}, errors.New("feedback cost counters must not be negative")
	}
	if p.ReportID != doc.ReportID {
		return eval.OutcomeRecord{}, errTargetNotFound
	}
	for _, row := range doc.ReadQueue {
		if row.EvidenceID == p.EvidenceID {
			return eval.OutcomeRecord{
				Schema:      eval.OutcomeSchema,
				ReportID:    p.ReportID,
				EvidenceID:  p.EvidenceID,
				Lane:        row.Lane,
				Rank:        row.Rank,
				Score:       row.Score,
				Verdict:     p.Verdict,
				FilesOpened: p.FilesOpened,
				ToolCalls:   p.ToolCalls,
				ReviewMS:    p.ReviewMS,
			}, nil
		}
	}
	return eval.OutcomeRecord{}, errTargetNotFound
}
