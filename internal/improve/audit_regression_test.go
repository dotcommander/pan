package improve

import (
	"math"
	"os"
	"path/filepath"
	"testing"
)

func TestCheckedMutationScoreRejectsNaNAndInf(t *testing.T) {
	t.Parallel()
	for _, bad := range []float64{math.NaN(), math.Inf(1), math.Inf(-1), -0.1, 1.1} {
		if _, err := checkedMutationScore(bad); err == nil {
			t.Fatalf("expected error for mutation score %v", bad)
		}
	}
}

func TestProviderReaderExcludesSubtreesAndSymlinks(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "private"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "private", "keys.go"), []byte("package private\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "public.go"), []byte("package main\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "private", "keys.go"), filepath.Join(root, "alias.go")); err != nil {
		t.Skip(err)
	}
	reader, err := newProviderReader(root, []string{"private"}, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := reader.path("private/keys.go"); err == nil {
		t.Fatal("expected excluded directory descendant to be rejected")
	}
	if _, _, err := reader.path("alias.go"); err == nil {
		t.Fatal("expected symlink to excluded target to be rejected")
	}
	files, err := reader.files("")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if f == "private/keys.go" {
			t.Fatalf("excluded directory file leaked in files(): %v", files)
		}
	}
}
