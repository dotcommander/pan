package bench

import (
	"context"
	"strings"
	"testing"
)

func TestInstanceValidateRejectsDotAndDotDotAndFlagCommit(t *testing.T) {
	t.Parallel()
	base := Instance{
		ID:               "valid-1",
		Repo:             "org/name",
		BaseCommit:       "abc123",
		ProblemStatement: "fix bug",
		Patch:            "diff --git a/a.go b/a.go\n",
	}
	for _, badID := range []string{".", "..", "a/b", `a\b`} {
		inst := base
		inst.ID = badID
		if err := inst.validate(); err == nil {
			t.Fatalf("expected error for instance_id %q", badID)
		}
	}
	for _, badCommit := range []string{"--help", "--output=/tmp/pwn", "abc 123", "abc\ndef"} {
		inst := base
		inst.BaseCommit = badCommit
		if err := inst.validate(); err == nil {
			t.Fatalf("expected error for base_commit %q", badCommit)
		}
	}
}

func TestResetWorkDirRejectsParentEscape(t *testing.T) {
	t.Parallel()
	workRoot := t.TempDir()
	if err := resetWorkDir(workRoot, workRoot); err == nil {
		t.Fatal("expected resetWorkDir to reject workRoot itself")
	}
	if err := resetWorkDir(workRoot, workRoot+"/.."); err == nil {
		t.Fatal("expected resetWorkDir to reject parent escape")
	}
}

func TestExtractArchiveRejectsFlagCommit(t *testing.T) {
	t.Parallel()
	_, err := extractArchive(context.Background(), t.TempDir(), "--output=/tmp/pwn", t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "invalid commit") {
		t.Fatalf("unexpected error: %v", err)
	}
}
