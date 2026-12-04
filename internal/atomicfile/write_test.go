package atomicfile

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestWriteReplacesCompleteOutputAndPreservesMode(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "nested", "spec.yaml")
	if err := Write(path, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	originalInfo, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := Write(path, []byte("complete replacement"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "complete replacement" {
		t.Fatalf("output = %q", got)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if gotMode := info.Mode().Perm(); gotMode != originalInfo.Mode().Perm() {
		t.Fatalf("mode = %v, want preserved %v", gotMode, originalInfo.Mode().Perm())
	}
	assertNoTemps(t, path)
}

func TestWriteNewDoesNotClobberExistingOutput(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "spec.yaml")
	if err := os.WriteFile(path, []byte("original"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := WriteNew(path, []byte("replacement"), 0o644); err == nil {
		t.Fatal("WriteNew unexpectedly overwrote existing output")
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "original" {
		t.Fatalf("output = %q, want original", got)
	}
	assertNoTemps(t, path)
}

func TestWriteRejectsDirectory(t *testing.T) {
	t.Parallel()
	path := t.TempDir()
	if err := Write(path, []byte("nope"), 0o600); err == nil {
		t.Fatal("Write directory error = nil")
	}
}

func assertNoTemps(t *testing.T, path string) {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(filepath.Dir(path), ".pan-*.tmp"))
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) != 0 {
		t.Fatalf("temporary outputs remain: %v", matches)
	}
}

func TestWriterParentAndExactModePolicies(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "nested")
	path := filepath.Join(dir, "hook")
	if err := WriteWithOptions(path, nil, 0o644, Options{}); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("write without parent: %v", err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("unexpected parent directory: %v", err)
	}
	if err := WriteWithOptions(path, nil, 0o600, Options{ParentMode: 0o750}); err != nil {
		t.Fatal(err)
	}
	if err := WriteWithOptions(path, []byte("hook"), 0o755, Options{ExactMode: true}); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o755 {
		t.Fatalf("hook mode = %v", info.Mode().Perm())
	}
	assertNoTemps(t, path)
}
