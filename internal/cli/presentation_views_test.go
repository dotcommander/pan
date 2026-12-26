package cli

import (
	"bytes"
	"strings"
	"testing"

	"github.com/dotcommander/pan/internal/analyze"
	"github.com/dotcommander/pan/internal/app"
	"github.com/dotcommander/pan/internal/retrieval"
	"github.com/dotcommander/pan/internal/review"
	"github.com/dotcommander/pan/internal/scan"
)

func TestWriteReviewBriefFormatsHumanSummary(t *testing.T) {
	t.Parallel()
	snap := analyze.Snapshot{Root: "/tmp/demo", Status: analyze.Status{Complete: true}}
	result := map[string]any{
		"overview": scan.OverviewReport{Files: 4, Symbols: 12, Edges: 9, TestFiles: 1, GoPackages: []string{"main"}},
		"read_queue": []review.ReadItem{
			{Rank: 1, Path: "internal/service.go", Score: 24, Lane: "prod", Why: []string{"risk:errors"}},
		},
		"workspace_hygiene": app.ReviewBriefHygiene{
			Counts:        scan.HygieneCounts{Tracked: 4, Untracked: 1, IgnoredSource: 2},
			UntrackedCode: []string{"scratch.go"},
		},
		"history":             scan.AuditHistoryReport{Hotspots: []scan.AuditHistoryHotspot{{Path: "internal/service.go"}}},
		"refactor_signatures": scan.RefactorReport{Groups: []scan.RefactorGroup{{ID: "dup-1"}}},
		"review_gates":        []string{"go test ./...", "go vet ./..."},
	}
	var out bytes.Buffer
	if err := writeReviewBrief(&out, snap, result); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	for _, want := range []string{"REVIEW BRIEF", "demo", "4 files · 12 symbols · 9 edges", "internal/service.go", "risk:errors", "ignored source 2", "scratch.go", "1 hotspots", "1 duplicate groups", "go test ./...", "→ pan scan risks"} {
		if !strings.Contains(got, want) {
			t.Fatalf("review brief missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "schema_version") {
		t.Fatalf("review brief leaked JSON envelope:\n%s", got)
	}
}

func TestWriteFindMatchesShowsHandlesOnDuplicates(t *testing.T) {
	t.Parallel()
	snap := analyze.Snapshot{Root: "/tmp/demo", Status: analyze.Status{Complete: true}}
	matches := []retrieval.SymbolMatch{
		{File: "a.go", Handle: "symbol:a.go::Run#method@10", Basis: "exact", Symbol: analyze.Symbol{Name: "Run", Kind: "method", Location: analyze.Location{Path: "a.go", Line: 10}}},
		{File: "b.go", Handle: "symbol:b.go::Run#method@20", Basis: "exact", Symbol: analyze.Symbol{Name: "Run", Kind: "method", Location: analyze.Location{Path: "b.go", Line: 20}}},
	}
	var out bytes.Buffer
	if err := writeFindMatches(&out, snap, "Run", matches); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	for _, want := range []string{"SYMBOL MATCHES", "a.go:10", "b.go:20", "symbol:a.go::Run#method@10", "→ pan context symbol symbol:a.go::Run#method@10"} {
		if !strings.Contains(got, want) {
			t.Fatalf("find view missing %q:\n%s", want, got)
		}
	}
}

func TestWriteCallEdgesPopulatedAndEmptyDiagnostics(t *testing.T) {
	t.Parallel()
	edges := []analyze.Edge{{From: "Caller", To: "Run", Confidence: "confirmed", Location: analyze.Location{Path: "main.go", Line: 14}}}
	var out bytes.Buffer
	if err := writeCallEdges(&out, analyze.Snapshot{Status: analyze.Status{Complete: true}}, "CALL EDGES", "Run", edges); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Caller → Run") || !strings.Contains(out.String(), "main.go:14") || !strings.Contains(out.String(), "[confirmed]") {
		t.Fatalf("populated call edges = %q", out.String())
	}

	out.Reset()
	emptySnap := analyze.Snapshot{
		Status:      analyze.Status{Complete: true},
		Diagnostics: []analyze.Diagnostic{{Level: "info", Message: "try symbol: CacheWarm"}},
	}
	if err := writeCallEdges(&out, emptySnap, "INCOMING CALLERS", "CacheWrm", nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "No matching edges") || !strings.Contains(out.String(), "try symbol: CacheWarm") {
		t.Fatalf("empty call edges = %q", out.String())
	}
}

func TestWriteHygieneAndChangesViews(t *testing.T) {
	t.Parallel()
	snap := analyze.Snapshot{Root: "/tmp/demo", Status: analyze.Status{Complete: true}}
	var out bytes.Buffer
	hygiene := scan.HygieneReport{
		GitAvailable: true,
		Counts:       scan.HygieneCounts{Tracked: 10, TrackedSource: 8, Untracked: 2, UntrackedCode: 1, Ignored: 5, IgnoredSource: 3},
		Issues:       []scan.HygieneIssue{{ID: "untracked_code", Severity: "high", Path: "tmp.go"}},
	}
	if err := writeHygiene(&out, snap, hygiene); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"WORKSPACE HYGIENE", "tracked 10 (source 8)", "ignored 5 (source 3)", "untracked_code", "tmp.go"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("hygiene view missing %q:\n%s", want, out.String())
		}
	}

	out.Reset()
	changes := scan.ChangesReport{
		GitAvailable: true,
		Days:         30,
		Commits:      12,
		FixCommits:   3,
		FilesTouched: 7,
		TopFiles:     []scan.FileChurn{{Path: "internal/app/app.go", Commits: 5, FixTouches: 2}},
	}
	if err := writeChanges(&out, snap, changes); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"RECENT CHANGES", "12 commits · 3 fix commits · 7 files touched", "internal/app/app.go", "2 fix"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("changes view missing %q:\n%s", want, out.String())
		}
	}
}
