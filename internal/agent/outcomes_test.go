package agent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dotcommander/pan/internal/eval"
)

func TestAppendOutcomeWritesJSONLWithPrivatePermissions(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "nested", "outcomes.jsonl")
	record := eval.OutcomeRecord{Schema: eval.OutcomeSchema, ReportID: "report", EvidenceID: "evidence", Verdict: eval.VerdictConfirmed}
	if err := AppendOutcome(path)(context.Background(), record); err != nil {
		t.Fatal(err)
	}
	contents, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(string(contents), "\n") {
		t.Fatalf("outcome is not JSONL: %q", contents)
	}
	var got eval.OutcomeRecord
	if decodeErr := json.Unmarshal([]byte(strings.TrimSpace(string(contents))), &got); decodeErr != nil {
		t.Fatal(decodeErr)
	}
	if got != record {
		t.Fatalf("outcome = %#v, want %#v", got, record)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm()&0o077 != 0 {
		t.Fatalf("outcome permissions = %o, want no group or other bits", info.Mode().Perm())
	}
}

func TestOpenOutcomeLedgerRejectsSymlinkAndInsecurePermissions(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	realFile := filepath.Join(dir, "real.jsonl")
	if err := os.WriteFile(realFile, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	linkPath := filepath.Join(dir, "link.jsonl")
	if err := os.Symlink(realFile, linkPath); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenOutcomeLedger(linkPath); err == nil {
		t.Fatal("expected symlink outcome ledger to be rejected")
	}
	worldReadable := filepath.Join(dir, "world.jsonl")
	if err := os.WriteFile(worldReadable, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenOutcomeLedger(worldReadable); err == nil {
		t.Fatal("expected group/other readable ledger to be rejected")
	}
	// Replace bound ledger after initialization -> append must fail.
	boundPath := filepath.Join(dir, "bound.jsonl")
	writer, err := OpenOutcomeLedger(boundPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(boundPath); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(boundPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writer(context.Background(), eval.OutcomeRecord{Schema: eval.OutcomeSchema, ReportID: "r", EvidenceID: "e", Verdict: eval.VerdictConfirmed}); err == nil {
		t.Fatal("expected replaced outcome ledger to fail TOCTOU check")
	}
}
