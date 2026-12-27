package scan

import (
	"context"
	"testing"

	"github.com/dotcommander/pan/internal/analyze"
)

func TestOrphansWithReferencesPrefersSemanticResult(t *testing.T) {
	t.Parallel()
	snap := analyze.Snapshot{SchemaVersion: analyze.SchemaVersion, Status: analyze.Status{Complete: true}, Symbols: []analyze.Symbol{{Name: "Unused", Kind: "function", Exported: true, Package: "example", Location: analyze.Location{Path: "source.go", Line: 1}}}}
	report, err := OrphansWithReferences(context.Background(), snap, 0, func(_ context.Context, candidate OrphanCandidate) (ReferenceResult, error) {
		if candidate.Name != "Unused" {
			t.Fatalf("candidate = %+v", candidate)
		}
		return ReferenceResult{Available: true, NonTest: 1}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(report.ZeroRefs) != 0 || len(report.TestOnlyRefs) != 0 {
		t.Fatalf("semantic reference must suppress orphan candidate: %+v", report)
	}
}

func TestOrphansWithReferencesClassifiesTestOnly(t *testing.T) {
	t.Parallel()
	snap := analyze.Snapshot{SchemaVersion: analyze.SchemaVersion, Status: analyze.Status{Complete: true}, Symbols: []analyze.Symbol{{Name: "Tested", Kind: "function", Exported: true, Package: "example", Location: analyze.Location{Path: "source.go", Line: 1}}}}
	report, err := OrphansWithReferences(context.Background(), snap, 0, func(context.Context, OrphanCandidate) (ReferenceResult, error) {
		return ReferenceResult{Available: true, Test: 1}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(report.TestOnlyRefs) != 1 || report.TestOnlyRefs[0].Name != "Tested" {
		t.Fatalf("test-only references = %+v", report.TestOnlyRefs)
	}
}

func TestOrphansSuppressesIncompleteAndStaleEvidence(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name   string
		status analyze.Status
	}{
		{"incomplete", analyze.Status{Complete: false}},
		{"stale", analyze.Status{Complete: true, Snapshot: &analyze.SnapshotInfo{Freshness: "stale"}}},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			snap := analyze.Snapshot{Status: test.status, Symbols: []analyze.Symbol{{Name: "Unused", Exported: true, Package: "p", Location: analyze.Location{Path: "source.go", Line: 2}}}}
			report, err := OrphansWithReferences(context.Background(), snap, 0, func(context.Context, OrphanCandidate) (ReferenceResult, error) {
				return ReferenceResult{Available: true}, nil
			})
			if err != nil {
				t.Fatal(err)
			}
			if len(report.ZeroRefs) > 0 || len(report.TestOnlyRefs) > 0 {
				t.Fatalf("incomplete evidence produced unused classification: %+v", report)
			}
		})
	}
}

func TestOrphansIncludeUnexported(t *testing.T) {
	t.Parallel()
	src := `package sample

func main() {}
func init() {}
var _ = 1
func usedHelper() {}
func deadHelper() {}
func Use() { usedHelper() }
`
	testSrc := `package sample

func TestHelper() {}
func BenchmarkHelper() {}
func ExampleHelper() {}
func FuzzHelper() {}
`
	snap := analyze.Snapshot{
		SchemaVersion: analyze.SchemaVersion,
		Status:        analyze.Status{Complete: true},
		Files: []analyze.File{
			{Path: "sample.go", Language: analyze.LanguageGo},
			{Path: "sample_test.go", Language: analyze.LanguageGo},
		},
		Captured: map[string][]byte{
			"sample.go":      []byte(src),
			"sample_test.go": []byte(testSrc),
		},
		Symbols: []analyze.Symbol{
			{Name: "main", Kind: "function", Package: "sample", Location: analyze.Location{Path: "sample.go", Line: 3}},
			{Name: "init", Kind: "function", Package: "sample", Location: analyze.Location{Path: "sample.go", Line: 4}},
			{Name: "_", Kind: "variable", Package: "sample", Location: analyze.Location{Path: "sample.go", Line: 5}},
			{Name: "usedHelper", Kind: "function", Package: "sample", Location: analyze.Location{Path: "sample.go", Line: 6}},
			{Name: "deadHelper", Kind: "function", Package: "sample", Location: analyze.Location{Path: "sample.go", Line: 7}},
			{Name: "Use", Kind: "function", Exported: true, Package: "sample", Location: analyze.Location{Path: "sample.go", Line: 8}},
			{Name: "TestHelper", Kind: "function", Exported: true, Package: "sample", Location: analyze.Location{Path: "sample_test.go", Line: 3}},
			{Name: "BenchmarkHelper", Kind: "function", Exported: true, Package: "sample", Location: analyze.Location{Path: "sample_test.go", Line: 4}},
			{Name: "ExampleHelper", Kind: "function", Exported: true, Package: "sample", Location: analyze.Location{Path: "sample_test.go", Line: 5}},
			{Name: "FuzzHelper", Kind: "function", Exported: true, Package: "sample", Location: analyze.Location{Path: "sample_test.go", Line: 6}},
		},
	}
	report, err := OrphansWithOptions(context.Background(), snap, OrphanOptions{IncludeUnexported: true})
	if err != nil {
		t.Fatal(err)
	}
	if report.Exported != 1 || report.Unexported != 2 {
		t.Fatalf("counts = exported:%d unexported:%d, want 1/2", report.Exported, report.Unexported)
	}
	var names []string
	for _, c := range report.ZeroRefs {
		names = append(names, c.Name)
	}
	if len(names) != 2 || names[0] != "deadHelper" || names[1] != "Use" {
		t.Fatalf("zero_refs = %v, want [deadHelper Use]", names)
	}
}

func TestOrphansSkipsNonGoSymbols(t *testing.T) {
	t.Parallel()
	snap := analyze.Snapshot{
		SchemaVersion: analyze.SchemaVersion,
		Status:        analyze.Status{Complete: true},
		Files: []analyze.File{
			{Path: "Formula/pan.rb", Language: analyze.LanguageForPath("Formula/pan.rb")},
			{Path: "sample.go", Language: analyze.LanguageGo},
		},
		Captured: map[string][]byte{
			"Formula/pan.rb": []byte("class Pan < Formula\n  def install\n  end\nend\n"),
			"sample.go":      []byte("package sample\nfunc deadGo() {}\n"),
		},
		Symbols: []analyze.Symbol{
			{Name: "install", Kind: "function", Exported: false, Location: analyze.Location{Path: "Formula/pan.rb", Line: 2}},
			{Name: "deadGo", Kind: "function", Exported: false, Package: "sample", Location: analyze.Location{Path: "sample.go", Line: 2}},
		},
	}
	report, err := OrphansWithOptions(context.Background(), snap, OrphanOptions{IncludeUnexported: true})
	if err != nil {
		t.Fatal(err)
	}
	if report.Exported != 0 || report.Unexported != 1 {
		t.Fatalf("counts = exported:%d unexported:%d, want 0/1", report.Exported, report.Unexported)
	}
	if len(report.ZeroRefs) != 1 || report.ZeroRefs[0].File != "sample.go" || report.ZeroRefs[0].Name != "deadGo" {
		t.Fatalf("zero_refs = %+v, want only sample.go deadGo", report.ZeroRefs)
	}
	if len(report.TestOnlyRefs) != 0 {
		t.Fatalf("test_only_refs = %+v, want empty", report.TestOnlyRefs)
	}
}
