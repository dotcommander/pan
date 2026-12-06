package scan

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseUnifiedDiffIgnoresHunkBodyHeaders(t *testing.T) {
	t.Parallel()
	diff := strings.Join([]string{
		"diff --git a/a.txt b/a.txt",
		"--- a.txt",
		"+++ a.txt",
		"@@ -1,2 +1,2 @@",
		"--- old comment",
		"+++ ../../../etc/passwd",
		"@@ -5,0 +6,1 @@",
		"+++ another injected header",
	}, "\n")
	files := parseUnifiedDiff(diff)
	if len(files) != 1 {
		t.Fatalf("got %d files, want 1", len(files))
	}
	if files[0].oldPath != "a.txt" || files[0].newPath != "a.txt" {
		t.Fatalf("hunk body corrupted paths: old=%q new=%q", files[0].oldPath, files[0].newPath)
	}
	if len(files[0].newRanges) != 2 {
		t.Fatalf("got %d hunks, want 2", len(files[0].newRanges))
	}
}

func TestStructuralDiffRejectsFlagRevisionAndOutsideRoot(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	outsideFile := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(outsideFile, []byte("package secret\nfunc Leak() {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := StructuralDiff(context.Background(), root, "--output="+outsideFile, DiffOptions{}); err == nil {
		t.Fatal("expected flag-like revision to be rejected")
	}

	rootFS, err := os.OpenRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rootFS.Close() }()
	var notes []string
	if _, ok := readWorktreeFileBounded(rootFS, "../secret.txt", &notes); ok {
		t.Fatal("expected traversal path to be rejected")
	}
	if len(notes) == 0 {
		t.Fatal("expected rejection note")
	}
}

func TestOverlayDiffFilesPropagatesCancellation(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, _, err := overlayDiffFiles(ctx, root, diffResolution{mode: DiffModeWorktree, base: diffNoRev}, []fileDiff{{newPath: "a.go", status: DiffFileModified}})
	if err == nil {
		t.Fatal("expected canceled context error")
	}
}
