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

func TestModelCacheEvictsAndReloadMerges(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	opts := ModelOptions{CacheDir: dir}
	c1 := modelScoreCache{entries: map[string]cachedModelScore{}}
	c2 := modelScoreCache{entries: map[string]cachedModelScore{}}

	storeModelScore(opts, &c1, "k1", cachedModelScore{Score: 5, Summary: "s1"})
	if err := persistDiskCache(opts, &c1); err != nil {
		t.Fatal(err)
	}
	storeModelScore(opts, &c2, "k2", cachedModelScore{Score: 6, Summary: "s2"})
	if err := persistDiskCache(opts, &c2); err != nil {
		t.Fatal(err)
	}
	merged := readCacheEntries(cachePath(opts))
	if len(merged) != 2 || merged["k1"].Score != 5 || merged["k2"].Score != 6 {
		t.Fatalf("reload-merge lost entries: %+v", merged)
	}
}
