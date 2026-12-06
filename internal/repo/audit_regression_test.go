package repo

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPreflightRejectsSymlinkedGuidanceAndNestedDirEscape(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "README.md"), []byte("SECRET EXTERNAL CONTENT\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "README.md"), filepath.Join(root, "README.md")); err != nil {
		t.Skip(err)
	}
	res, err := Preflight(root, root, false)
	if err != nil {
		t.Fatal(err)
	}
	if res.Purpose != nil && res.Purpose.Summary != "" {
		t.Fatalf("symlinked README leaked summary: %q", res.Purpose.Summary)
	}
}

func TestModulePathRejectsSymlinkEscape(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "go.mod")
	if err := os.WriteFile(outside, []byte("module example.com/leaked\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "go.mod")); err != nil {
		t.Skip(err)
	}
	if got := ModulePath(root); got != "" {
		t.Fatalf("ModulePath followed symlink: %q", got)
	}
}
