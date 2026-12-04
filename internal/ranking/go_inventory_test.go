package ranking

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/dotcommander/pan/internal/analyze"
	"github.com/dotcommander/pan/internal/config"
)

func TestGoSourceInventoryParityAfterCapture(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	for _, dir := range []string{"empty", "internal/alpha", "internal/zero", ".hidden/empty", "vendor/empty"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	for path, body := range map[string]string{"main.go": "package main\nfunc main() {}\n", "internal/alpha/a.go": "package alpha\n", "internal/alpha/asset.txt": "asset"} {
		if err := os.WriteFile(filepath.Join(root, path), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	source, err := NewGoSource(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	patterns := []string{"internal/*", "internal/*/*.go", "empty", "*", "["}
	expected := make(map[string][]string)
	for _, pattern := range patterns {
		matches, globErr := filepath.Glob(filepath.Join(root, pattern))
		if pattern == "[" {
			if globErr == nil {
				t.Fatal("invalid pattern accepted")
			}
			continue
		}
		// Flow excludes hidden and vendor directories before capture.
		filtered := matches[:0]
		for _, path := range matches {
			rel, _ := filepath.Rel(root, path)
			if !goPathExcluded(rel + "/_") {
				filtered = append(filtered, path)
			}
		}
		expected[pattern] = filtered
	}
	paths := source.Paths()
	if len(paths) == 0 {
		t.Fatal("empty captured inventory")
	}
	if &paths[0] != &source.Paths()[0] {
		t.Fatal("Paths rebuilt its request-scoped projection")
	}
	if err := os.RemoveAll(filepath.Join(root, "internal")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(root, "empty")); err != nil {
		t.Fatal(err)
	}
	for _, pattern := range patterns {
		actual, globErr := source.Glob(filepath.Join(root, pattern))
		if pattern == "[" {
			if !errors.Is(globErr, filepath.ErrBadPattern) {
				t.Fatalf("pattern error = %v", globErr)
			}
			continue
		}
		if globErr != nil {
			t.Fatal(globErr)
		}
		if !reflect.DeepEqual(actual, expected[pattern]) {
			t.Fatalf("Glob(%q) = %v, want %v", pattern, actual, expected[pattern])
		}
	}
	if !source.Exists("empty") || !source.Exists(filepath.Join(root, "internal/zero")) {
		t.Fatal("captured empty directory lost")
	}
	entries, err := source.ReadDir("internal")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
		if !entry.IsDir() {
			t.Fatalf("%s lost directory classification", entry.Name())
		}
	}
	if !reflect.DeepEqual(names, []string{"alpha", "zero"}) {
		t.Fatalf("directory entries = %v", names)
	}
	if entries, err := source.ReadDir("empty"); err != nil || len(entries) != 0 {
		t.Fatalf("empty directory = %v, %v", entries, err)
	}
	if _, err := source.ReadDir("missing"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing directory error = %v", err)
	}
}

func TestGoSourceFilteredInventoryRemainsAdmitted(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "empty"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a.go", "b.go"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte("package fixture\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	snap, err := analyze.Capture(context.Background(), root, config.Default())
	if err != nil {
		t.Fatal(err)
	}
	snap.Files = snap.Files[:1]
	index := NewGoSnapshot(snap, GoConfig{})
	if err := index.Build(context.Background()); err != nil {
		t.Fatal(err)
	}
	source := index.Source()
	if source.Exists("empty") || source.Exists("b.go") {
		t.Fatalf("filtered capture gained paths: %v", source.Paths())
	}
	if _, err := source.ReadFile("b.go"); err == nil {
		t.Fatal("read excluded file bytes")
	}
	if _, err := source.Syntax("b.go"); err == nil {
		t.Fatal("read excluded file syntax")
	}
	if got := source.Paths(); !reflect.DeepEqual(got, []string{"a.go"}) {
		t.Fatalf("admitted files = %v", got)
	}
}
