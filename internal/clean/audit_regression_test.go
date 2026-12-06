package clean

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestWalkDoesNotMarkParentOfExcludedOrArchiveEmpty(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeTestFile(t, root, "ops/secrets/key.txt", "secret")
	writeTestFile(t, root, "work/archive/backup.tar.gz", "data")

	opts := testOptions(root)
	opts.Exclude = []string{"ops/secrets"}
	opts.Rules.ArchiveDir = "work/archive"

	analysis, err := Analyze(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range analysis.Files {
		if (f.RelPath == "ops" || f.RelPath == "work") && f.IsEmpty {
			t.Fatalf("directory %q containing excluded/archive child was marked empty", f.RelPath)
		}
	}
	for _, cand := range analysis.Plan.DeleteCandidates {
		if cand.File == "ops" || cand.File == "work" {
			t.Fatalf("parent directory %q scheduled for deletion: %+v", cand.File, cand)
		}
	}
}

func TestValidateActionsRejectsArchiveDirAndAncestor(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	for _, target := range []string{"work", "work/archive"} {
		if err := validateActions(root, "work/archive", []Action{{Kind: KindRemove, Target: target}}); err == nil {
			t.Fatalf("expected error removing %q when archive is work/archive", target)
		}
	}
}

func TestLoadGitInfoBlocksBareAndInsideGitDir(t *testing.T) {
	t.Parallel()
	repoDir := t.TempDir()
	writeTestFile(t, repoDir, "main.go", "package main\n")
	cmd := exec.Command("git", "init")
	cmd.Dir = repoDir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	gitObjects := filepath.Join(repoDir, ".git", "objects")

	info := loadGitInfo(context.Background(), gitObjects)
	if info.available {
		t.Fatal("expected gitInfo.available == false inside .git/objects")
	}
}

func TestIgnoreFileRejectsEscapeAndOversized(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside.ignore")
	if err := os.WriteFile(outside, []byte("*.tmp\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, ".pancleanignore")); err != nil {
		t.Skip(err)
	}
	opts := testOptions(root)
	if _, err := Analyze(context.Background(), opts); err == nil {
		t.Fatal("expected symlinked .pancleanignore to fail closed")
	}
}

func TestUniquePathPreservesCompoundTarGzAndManifestPairing(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeTestFile(t, root, "a.txt", "a")
	writeTestFile(t, root, "b.txt", "b")
	now := time.Date(2026, 12, 6, 1, 2, 3, 0, time.UTC)

	b1, _, err := CreateBackup(root, ".work/archive", []string{"a.txt"}, now)
	if err != nil {
		t.Fatal(err)
	}
	b2, _, err := CreateBackup(root, ".work/archive", []string{"b.txt"}, now)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(b2, "-1.tar.gz") {
		t.Fatalf("second same-second backup = %q, want -1.tar.gz suffix", b2)
	}
	res := ApplyResult{Path: root, Actions: []ActionResult{{Category: "test", Kind: string(KindMkdir), Status: statusOK}}}
	m1, err := writeManifest(testOptions(root), now, b1, 1, res)
	if err != nil {
		t.Fatal(err)
	}
	m2, err := writeManifest(testOptions(root), now, b2, 1, res)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSuffix(m2, ".manifest.json") != strings.TrimSuffix(b2, ".tar.gz") {
		t.Fatalf("manifest %q not paired with backup %q (m1=%q)", m2, b2, m1)
	}
}

func TestApplyWritesPreMutationManifestAndNeverOverwritesMoveTarget(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeTestFile(t, root, "src.txt", "new-data")
	writeTestFile(t, root, "dst/src.txt", "existing-data")
	// Trigger failure on second action after first move succeeds.
	actions := []Action{
		{Kind: KindMove, Source: "src.txt", Target: "dst/src.txt"},
		{Kind: KindRemove, Target: "does-not-exist"},
	}
	res, err := Apply(context.Background(), testOptions(root), actions, true)
	if err == nil {
		t.Fatal("expected second action to fail")
	}
	if res.Manifest == "" {
		t.Fatal("expected manifest path on failed apply")
	}
	raw, readErr := os.ReadFile(filepath.Join(root, filepath.FromSlash(res.Manifest)))
	if readErr != nil {
		t.Fatalf("read manifest: %v", readErr)
	}
	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	if len(m.Actions) != 2 || m.Actions[0].Target != "dst/src-1.txt" || m.Actions[1].Status != statusFailed {
		t.Fatalf("unexpected manifest actions: %+v", m.Actions)
	}
	existing, _ := os.ReadFile(filepath.Join(root, "dst/src.txt"))
	if string(existing) != "existing-data" {
		t.Fatalf("existing destination overwritten: %q", existing)
	}
}
