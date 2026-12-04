package improve

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestHistoryLoadsSchemaLessJanitorJSONLReadOnly(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "history.jsonl")
	want := legacyHistoryRecord()
	line, marshalErr := json.Marshal(legacyHistoryWire(want))
	if marshalErr != nil {
		t.Fatal(marshalErr)
	}
	if err := os.WriteFile(path, append(line, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}

	history := NewHistory(path)
	records, err := history.Load()
	if err != nil {
		t.Fatal(err)
	}
	assertLegacyHistoryRecord(t, records, want)
	if _, err := os.Stat(historyDBPath(path)); !os.IsNotExist(err) {
		t.Fatalf("read-only load created database: %v", err)
	}
}

func legacyHistoryRecord() Record {
	return Record{
		Timestamp:          time.Date(2026, 9, 12, 14, 30, 0, 0, time.UTC),
		StrategyID:         "janitor/strategy/v7",
		RunType:            RunTypePrep,
		RepoPath:           "/tmp/legacy-repo",
		Branch:             "main",
		Provider:           "local",
		Model:              "model-a",
		Success:            true,
		Reason:             "coverage raised",
		Outcome:            "coverage_increased",
		FeeEarned:          1.25,
		LinesDeleted:       9,
		LinesAdded:         3,
		NetReduction:       6,
		SymbolsDeleted:     2,
		SymbolsAdded:       1,
		SymbolsModified:    4,
		NetSymbolReduction: 1,
		StructuralMetrics:  true,
		DryRun:             true,
		Prep:               &PrepContext{CoverageIncreased: true, Targets: []PrepTargetContext{{RepoRelFile: "pkg/a.go", Outcome: "accepted"}}},
		Target:             &TargetContext{Source: "scan", RiskLanes: []string{"architecture"}},
		Refactor:           &RefactorContext{PackagePreflightMillis: 12, CandidateSource: "symbols"},
		Candidates:         &CandidatePacket{Files: []CandidateFile{{Path: "pkg/a.go", Lane: "surface", Actionability: "inspect"}}, SkippedSignals: []string{"history"}},
	}
}

func legacyHistoryWire(record Record) map[string]any {
	return map[string]any{
		"timestamp":            record.Timestamp,
		"strategy_id":          record.StrategyID,
		"run_type":             record.RunType,
		"repo_path":            record.RepoPath,
		"branch":               record.Branch,
		"provider":             record.Provider,
		modelField:             record.Model,
		"success":              record.Success,
		"reason":               record.Reason,
		"outcome":              record.Outcome,
		"fee_earned":           record.FeeEarned,
		"lines_deleted":        record.LinesDeleted,
		"lines_added":          record.LinesAdded,
		"net_line_reduction":   record.NetReduction,
		"symbols_deleted":      record.SymbolsDeleted,
		"symbols_added":        record.SymbolsAdded,
		"symbols_modified":     record.SymbolsModified,
		"net_symbol_reduction": record.NetSymbolReduction,
		"structural_metrics":   record.StructuralMetrics,
		"dry_run":              record.DryRun,
		"prep":                 record.Prep,
		"target_context":       record.Target,
		"refactor_context":     record.Refactor,
		"candidate_packet":     record.Candidates,
	}
}

func assertLegacyHistoryRecord(t *testing.T, records []Record, want Record) {
	t.Helper()
	if len(records) != 1 {
		t.Fatalf("records = %#v", records)
	}
	got := records[0]
	assertLegacyHistoryMetadata(t, got, want)
	assertLegacyHistoryContexts(t, got)
}

func assertLegacyHistoryMetadata(t *testing.T, got, want Record) {
	t.Helper()
	if got.Schema != "" || got.StrategyID != want.StrategyID || got.Provider != want.Provider || got.Model != want.Model || got.FeeEarned != want.FeeEarned || got.NetSymbolReduction != want.NetSymbolReduction || !got.StructuralMetrics {
		t.Fatalf("legacy metadata = %#v", got)
	}
}

func assertLegacyHistoryContexts(t *testing.T, got Record) {
	t.Helper()
	if got.Prep == nil || got.Target == nil || got.Refactor == nil || got.Candidates == nil {
		t.Fatalf("legacy contexts = %#v", got)
	}
	if got.Prep.Targets[0].Outcome != "accepted" || got.Target.RiskLanes[0] != "architecture" || got.Refactor.CandidateSource != "symbols" || got.Candidates.Files[0].Actionability != "inspect" {
		t.Fatalf("legacy contexts = %#v", got)
	}
}
