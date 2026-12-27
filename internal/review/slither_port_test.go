package review

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dotcommander/pan/internal/scan"
	"github.com/dotcommander/pan/internal/sys"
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

func TestSummaryReportsTopKSaturation(t *testing.T) {
	t.Parallel()
	report := Report{
		ReadQueue: []ReadItem{
			{Rank: 1, Path: "a.go", Score: 30, Lane: LaneKept},
			{Rank: 2, Path: "b.go", Score: 30, Lane: LaneKept},
			{Rank: 3, Path: "c.go", Score: 10, Lane: LaneAlternate},
		},
	}
	s := NewSummary(report)
	if s.RankingHealth.Slots != 3 || s.RankingHealth.DistinctTopKScores != 2 {
		t.Fatalf("ranking health = %+v", s.RankingHealth)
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

func TestScrubSecretsRedactsCredentials(t *testing.T) {
	t.Parallel()
	scrubbed := sys.ScrubSecrets("token=supersecret123456 Bearer abcdefghijklmnop")
	if strings.Contains(scrubbed, "supersecret123456") || strings.Contains(scrubbed, "abcdefghijklmnop") {
		t.Fatalf("secret leaked in scrubbed output: %q", scrubbed)
	}
}
