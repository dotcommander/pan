package repo

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRelativeAndRootedPathPolicies(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "source"), []byte("abc"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := RelativePath(root, filepath.Join(root, "source")); err != nil || got != "source" {
		t.Fatalf("absolute contained path = %q, %v", got, err)
	}
	if got, err := RelativePath(root, "."); err != nil || got != "." {
		t.Fatalf("root target = %q, %v", got, err)
	}
	for _, path := range []string{".", "../outside", filepath.Join(root, "source")} {
		if _, _, err := JoinRelativeFile(root, path); err == nil {
			t.Fatalf("accepted relative file %q", path)
		}
	}
	if _, _, err := JoinRelativeFile(root, "new/file"); err != nil {
		t.Fatal(err)
	}
	if err := RejectSymlinks(root, "new/file", true); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("source", filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	if err := RejectSymlinks(root, "link", false); err != nil {
		t.Fatalf("leaf symlink action rejected: %v", err)
	}
	if err := RejectSymlinks(root, "link", true); err == nil {
		t.Fatal("leaf symlink traversal accepted")
	}
	if data, err := ReadFile(root, "source", 3); err != nil || string(data) != "abc" {
		t.Fatalf("rooted read = %q, %v", data, err)
	}
	if _, err := ReadFile(root, "source", 2); err == nil {
		t.Fatal("oversized read accepted")
	}
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "private"), []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "escape")); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadFile(root, "escape/private", 100); err == nil {
		t.Fatal("rooted read escaped via symlink")
	}
}
