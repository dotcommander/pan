package scan

import (
	"slices"
	"testing"
)

func TestSourcePathsExcludesWorkspaceScratchDir(t *testing.T) {
	t.Parallel()
	paths := []string{
		".work/audit/probe.go",
		".work/docs/verify.py",
		"./.work/nested/file.ts",
		".work",
		"local_debug.go",
		"pkg/work.go",
		"README.md",
	}
	got := sourcePaths(paths)
	want := []string{"local_debug.go", "pkg/work.go"}
	if !slices.Equal(got, want) {
		t.Fatalf("sourcePaths() = %v, want %v", got, want)
	}
}
