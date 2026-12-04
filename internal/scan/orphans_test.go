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
