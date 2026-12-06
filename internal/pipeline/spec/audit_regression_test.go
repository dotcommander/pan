package spec

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestScanOutputPathRejectsTraversal(t *testing.T) {
	t.Parallel()
	for _, bad := range []string{"", ".", "..", "../config", "a/b", `a\b`, "a:b"} {
		if _, err := ScanOutputPath(bad); err == nil {
			t.Fatalf("expected ScanOutputPath(%q) to fail", bad)
		}
	}
}

func TestProjectNameFromSanitizesPackageJSON(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"name":"../../../../tmp/evil"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	got := ProjectName(dir)
	if strings.ContainsAny(got, "/\\") || strings.Contains(got, "..") {
		t.Fatalf("ProjectName returned unsafe path component %q", got)
	}
}

func TestLoadReaderBoundsSpecSize(t *testing.T) {
	t.Parallel()
	oversized := bytes.Repeat([]byte("a"), maxSpecBytes+10)
	if _, err := LoadReader("huge.yaml", bytes.NewReader(oversized)); err == nil {
		t.Fatal("expected oversized spec to be rejected")
	}
}
