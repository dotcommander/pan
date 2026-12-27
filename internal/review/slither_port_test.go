package review

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/dotcommander/pan/internal/config"
	"github.com/dotcommander/pan/internal/scan"
)

func TestComposeGivesZeroChurnBonusToCreationDominatedFiles(t *testing.T) {
	t.Parallel()
	report := Compose(Packets{
		Changes: scan.ChangesReport{
			GitAvailable: true,
			Days:         30,
			TopFiles: []scan.FileChurn{
				{Path: "new_big.go", Commits: 3, LinesChanged: 1500, AfterCreation: 50, ChurnProfile: scan.ChurnProfileCreationDominated},
				{Path: "patched.go", Commits: 3, FixTouches: 2, LinesChanged: 200, AfterCreation: 150, ChurnProfile: scan.ChurnProfileRecurringFixes, AuthorCount: 1, TopAuthorShare: 1},
			},
		},
	}, 0)
	byPath := map[string]ReadItem{}
	for _, item := range report.ReadQueue {
		byPath[item.Path] = item
	}
	if byPath["new_big.go"].Score != 0 {
		t.Fatalf("creation-dominated score = %d, want 0 (%+v)", byPath["new_big.go"].Score, byPath["new_big.go"])
	}
	if byPath["patched.go"].Score <= 0 || !slices.Contains(byPath["patched.go"].Why, "churn_profile:recurring-fixes") {
		t.Fatalf("patched.go = %+v", byPath["patched.go"])
	}
}

func TestCullDeduplicatesSiblingSurfacesAndCapsKeptAt24(t *testing.T) {
	t.Parallel()
	var siblings []ReadItem
	for i := range 15 {
		siblings = append(siblings, ReadItem{
			Rank:  i + 1,
			Path:  fmt.Sprintf("internal/handlers/h%02d.go", i),
			Score: 25,
			Why:   []string{"risk:api-contracts", "churn:3 commits in last 30 days"},
		})
	}
	siblings = append(siblings, ReadItem{Rank: 16, Path: "internal/lonely.go", Score: 12, Why: []string{"risk:security"}})
	disp := CullDispositions(siblings)
	if disp[0].Lane != LaneKept || disp[1].Lane != LaneDuplicate || disp[15].Lane != LaneNeedsEvidence {
		t.Fatalf("dispositions[0,1,15] = %+v, %+v, %+v", disp[0], disp[1], disp[15])
	}

	var many []ReadItem
	for i := range 28 {
		many = append(many, ReadItem{
			Rank:  i + 1,
			Path:  fmt.Sprintf("pkg%02d/file.go", i),
			Score: 30,
			Why:   []string{"risk:security", "churn:3 commits in last 30 days"},
		})
	}
	manyDisp := CullDispositions(many)
	kept, overflow := 0, 0
	for _, d := range manyDisp {
		if d.Lane == LaneKept {
			kept++
		} else if d.Lane == LaneAlternate && d.Reason == "strong seed beyond kept cap" {
			overflow++
		}
	}
	if kept != 24 || overflow != 4 {
		t.Fatalf("kept=%d overflow=%d, want 24/4", kept, overflow)
	}
}

func TestSummaryReportsTopKSaturationAndScoringHealth(t *testing.T) {
	t.Parallel()
	report := Report{
		ReadQueue: []ReadItem{
			{Rank: 1, Path: "a.go", Score: 30, Lane: LaneKept, ModelVerdict: &ModelVerdict{Status: "success", Score: 5}},
			{Rank: 2, Path: "b.go", Score: 30, Lane: LaneKept, ModelVerdict: &ModelVerdict{Status: "success", Score: 4}},
			{Rank: 3, Path: "c.go", Score: 10, Lane: LaneAlternate},
		},
		scoringStats: &modelScoringStats{configured: true, cacheHits: 1, cacheMisses: 1},
	}
	s := NewSummary(report)
	if s.RankingHealth.Slots != 3 || s.RankingHealth.DistinctTopKScores != 2 {
		t.Fatalf("ranking health = %+v", s.RankingHealth)
	}
	if s.ScoringHealth.ConfiguredMode != "model" || s.ScoringHealth.SelectionMode != "mixed" || s.ScoringHealth.CacheHits != 1 {
		t.Fatalf("scoring health = %+v", s.ScoringHealth)
	}
}

func TestActionabilityProofObligationAndVerifyCmd(t *testing.T) {
	t.Parallel()
	hotspot := ReadItem{
		EvidenceID: "sha256:" + strings.Repeat("a", 64),
		Path:       "internal/core/hub.go",
		Score:      15,
		Lane:       LaneAlternate,
		Why:        []string{"risk:architecture", "churn:4 commits in last 30 days"},
	}
	if got := ClassifyActionability(hotspot); got != ActionabilityHotspot {
		t.Fatalf("actionability = %q, want hotspot", got)
	}
	proof, err := BuildProofObligation(hotspot)
	if err != nil {
		t.Fatal(err)
	}
	if proof.Hypothesis != "Hotspot-not-defect hypothesis" || !strings.Contains(proof.PromotionGate, "never defect promotion") {
		t.Fatalf("proof = %+v", proof)
	}

	// VerifyCmd POSIX quoting and repo-aware manifest resolution.
	if cmd := VerifyCmdForPath("", "scripts/check;echo BAD.sh"); cmd != "bash -n 'scripts/check;echo BAD.sh'" {
		t.Fatalf("shell verify cmd = %q", cmd)
	}
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/m\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "internal/foo"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "internal/foo/foo.go"), []byte("package foo\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if cmd := VerifyCmdForPath(root, "internal/foo/foo.go"); cmd != "go test ./internal/foo/..." {
		t.Fatalf("go verify cmd = %q", cmd)
	}
}

func TestJevScorerConcurrencyNamespaceAndSecretScrubbing(t *testing.T) {
	t.Parallel()
	var jevCalls, batchCalls atomic.Int32
	jevSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		jevCalls.Add(1)
		_, _ = w.Write([]byte(`{"model":"jev-test","answers":{"q0":{"type":"score","score":3.8}}}`))
	}))
	t.Cleanup(jevSrv.Close)

	batchSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		batchCalls.Add(1)
		var req struct {
			Messages []struct{ Content string }
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		_, _ = w.Write([]byte(`{"model":"batch-test","choices":[{"message":{"role":"assistant","content":"[{\"index\":0,\"score\":4,\"summary\":\"token=supersecret123456\",\"reasons\":[\"Bearer abcdefghijklmnop\"]}]"}}]}`))
	}))
	t.Cleanup(batchSrv.Close)

	if _, err := (ModelOptions{Local: true, Jev: true}).Resolve(); err == nil {
		t.Fatal("expected --local and --jev to be mutually exclusive")
	}

	dir := t.TempDir()
	report := Report{ReadQueue: []ReadItem{{Rank: 1, Path: "auth.go", Score: 30, Lane: LaneKept, Why: []string{"risk:security", "churn:3 commits in last 30 days"}}}}
	jevOpts := ModelOptions{Model: "shared-model", BaseURL: jevSrv.URL, Jev: true, JevConfig: config.Default().ReviewJev, CacheDir: dir}
	jevReport, err := jevOpts.Score(context.Background(), report)
	if err != nil {
		t.Fatal(err)
	}
	if jevReport.ReadQueue[0].ModelVerdict == nil || jevReport.ReadQueue[0].ModelVerdict.Score != 5 {
		t.Fatalf("jev verdict = %+v, want score 5", jevReport.ReadQueue[0].ModelVerdict)
	}
	// Same model name & cache dir on batch endpoint must NOT hit Jev cache entry.
	batchOpts := ModelOptions{Model: "shared-model", BaseURL: batchSrv.URL + "/v1", CacheDir: dir}
	batchReport, err := batchOpts.Score(context.Background(), report)
	if err != nil {
		t.Fatal(err)
	}
	if jevCalls.Load() != 1 || batchCalls.Load() != 1 {
		t.Fatalf("cache namespace collision: jev=%d batch=%d", jevCalls.Load(), batchCalls.Load())
	}
	verdict := batchReport.ReadQueue[0].ModelVerdict
	if strings.Contains(verdict.Summary, "supersecret123456") || strings.Contains(strings.Join(verdict.Reasons, ","), "abcdefghijklmnop") {
		t.Fatalf("secret leaked in model verdict: %+v", verdict)
	}

	// Verify 4-worker pool limits and cutoff margin.
	if got := modelScoreLimit(10, 100); got != 35 {
		t.Fatalf("modelScoreLimit(10,100) = %d, want 35", got)
	}
}
