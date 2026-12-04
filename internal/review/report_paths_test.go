package review

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/dotcommander/pan/internal/analyze"
)

func TestComposeKeepsSourceCompatibleFilesystemFallbackPaths(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeReportPathFixture(t, root, "go.mod", []byte("module example.com/fixture\n"))
	writeReportPathFixture(t, root, "main.go", []byte("package main\n"))
	writeReportPathFixture(t, root, "go.sum", []byte("module checksum\n"))
	writeReportPathFixture(t, root, "vendor/example/dep.go", []byte("package example\n"))
	paths, err := ReportPaths(analyze.Snapshot{Root: root, Captured: map[string][]byte{
		"go.mod": []byte("module example.com/fixture\n"), "main.go": []byte("package main\n"), "go.sum": []byte("module checksum\n"), "vendor/example/dep.go": []byte("package example\n"), "binary.txt": []byte("text\x00more"), "invalid.txt": {'x', 0xff},
	}, Files: []analyze.File{
		{Path: "go.mod", Size: 27},
		{Path: "main.go", Size: 13},
		{Path: "go.sum", Size: 16},
		{Path: "vendor/example/dep.go", Size: 16},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(paths, []string{"go.mod", "main.go"}) {
		t.Fatalf("report paths = %v", paths)
	}
	report := Compose(Packets{Paths: paths}, 0)
	if len(report.ReadQueue) != 2 {
		t.Fatalf("read queue = %#v", report.ReadQueue)
	}
	for _, item := range report.ReadQueue {
		if item.Score != 0 || !slices.Equal(item.Why, []string{"low-signal"}) {
			t.Fatalf("fallback item = %#v", item)
		}
	}
}

func TestReportPathsRejectsBinaryAndInvalidUTF8(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	valid := []byte("module example.com/fixture\n")
	writeReportPathFixture(t, root, "go.mod", valid)
	writeReportPathFixture(t, root, "binary.txt", []byte("text\x00more"))
	writeReportPathFixture(t, root, "invalid.txt", []byte{'x', 0xff})
	paths, err := ReportPaths(analyze.Snapshot{Root: root, Captured: map[string][]byte{
		"go.mod": []byte("module example.com/fixture\n"), "main.go": []byte("package main\n"), "go.sum": []byte("module checksum\n"), "vendor/example/dep.go": []byte("package example\n"), "binary.txt": []byte("text\x00more"), "invalid.txt": {'x', 0xff},
	}, Files: []analyze.File{
		{Path: "go.mod", Size: int64(len(valid))},
		{Path: "binary.txt", Size: int64(len("text\x00more"))},
		{Path: "invalid.txt", Size: 2},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(paths, []string{"go.mod"}) {
		t.Fatalf("report paths = %v", paths)
	}
}

func writeReportPathFixture(t *testing.T, root, path string, content []byte) {
	t.Helper()
	fullPath := filepath.Join(root, filepath.FromSlash(path))
	if err := os.MkdirAll(filepath.Dir(fullPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fullPath, content, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestReportEvidenceUsesAdmittedCapture(t *testing.T) {
	t.Parallel()
	snap := analyze.Snapshot{Files: []analyze.File{{Path: "empty.txt"}, {Path: "a.go"}}, Captured: map[string][]byte{"empty.txt": {}, "a.go": []byte("package a\n"), "hidden.go": []byte("package hidden\n")}}
	paths, err := ReportPaths(snap)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(paths, []string{"empty.txt", "a.go"}) {
		t.Fatalf("paths = %v", paths)
	}
	hashes, err := CapturedContentHashes(snap)
	if err != nil {
		t.Fatal(err)
	}
	if len(hashes) != 2 || hashes["a.go"] == "" || hashes["empty.txt"] == "" {
		t.Fatalf("hashes = %#v", hashes)
	}
}

func TestReportEvidenceRejectsMissingCapture(t *testing.T) {
	t.Parallel()
	snap := analyze.Snapshot{Files: []analyze.File{{Path: "missing.txt"}}}
	if paths, err := ReportPaths(snap); err == nil || paths != nil {
		t.Fatalf("missing report capture = %v, %v", paths, err)
	}
	if hashes, err := CapturedContentHashes(snap); err == nil || hashes != nil {
		t.Fatalf("missing hash capture = %v, %v", hashes, err)
	}
}
