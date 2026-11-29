package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadRepoLocalAbsentAndPresent(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if local, err := LoadRepoLocal(dir); err != nil || local != nil {
		t.Fatalf("absent overlay = (%v, %v), want (nil, nil)", local, err)
	}
	path := filepath.Join(dir, RepoLocalFileName)
	content := "exclude:\n  - dist\nstructure:\n  boundaries:\n    - path: src/features/*\n      kind: feature\n"
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	local, err := LoadRepoLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(local.Exclude) != 1 || local.Exclude[0] != "dist" {
		t.Fatalf("exclude = %v", local.Exclude)
	}
	if local.Structure == nil || len(local.Structure.Boundaries) != 1 || local.Structure.Boundaries[0].Kind != "feature" {
		t.Fatalf("structure = %+v", local.Structure)
	}
}

func TestLoadRepoLocalRejectsUnknownFields(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, RepoLocalFileName)
	if err := os.WriteFile(path, []byte("structurez: {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadRepoLocal(dir); err == nil {
		t.Fatal("unknown fields must fail loudly")
	}
}

func TestLoadRepoLocalRejectsInvalidBoundaryKind(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, RepoLocalFileName)
	if err := os.WriteFile(path, []byte("structure:\n  boundaries:\n    - path: src\n      kind: banana\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadRepoLocal(dir); err == nil {
		t.Fatal("unknown boundary kind must fail")
	}
}

func TestMergeRepoLocalReplacesStructureAndExtendsExcludes(t *testing.T) {
	t.Parallel()
	base := Config{Exclude: []string{"node_modules"}, Structure: StructureRules{Entries: []string{"src/old.ts"}}}
	local := RepoLocalConfig{
		Exclude:   []string{"dist"},
		Structure: &StructureRules{EntryManifests: []string{"pi.extensions"}},
	}
	merged := base.MergeRepoLocal(local)
	if len(merged.Exclude) != 2 {
		t.Fatalf("exclude = %v, want both entries", merged.Exclude)
	}
	if len(merged.Structure.Entries) != 0 || len(merged.Structure.EntryManifests) != 1 {
		t.Fatalf("structure must be replaced, got %+v", merged.Structure)
	}
}
