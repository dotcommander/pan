package review

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestParseDocumentRejectsForgedEvidenceID(t *testing.T) {
	t.Parallel()
	item := ReadItem{Rank: 1, Path: "a.go", Score: 10, Lane: LaneKept, Why: []string{"reason"}}
	item.EvidenceID = strings.Replace(EvidenceIdentity(item), "a", "b", 1)
	if len(item.EvidenceID) != identityTotalLen {
		item.EvidenceID = "sha256:" + strings.Repeat("f", 64)
	}
	doc := Document{
		Schema:    DocumentSchema,
		Top:       10,
		Days:      14,
		ReadQueue: []ReadItem{item},
	}
	doc.ReportID = reportIdentity(doc)
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ParseDocument(raw); err == nil {
		t.Fatal("expected ParseDocument to reject forged evidence_id")
	}
}
