package review

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/dotcommander/pan/internal/pipeline/spec"
	"github.com/dotcommander/pan/internal/ranking"
)

func TestReviewUsesCapturedInventoryAfterWorktreeDeletion(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	path := filepath.Join(root, "main.go")
	if err := os.WriteFile(path, []byte("package main\nfunc Run() {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	m := ranking.NewGo(root, ranking.GoConfig{})
	if err := m.Build(context.Background()); err != nil {
		t.Fatal(err)
	}
	s := &spec.Spec{Phases: []spec.Phase{{Name: "main", Files: []string{"*.go"}, Stages: []spec.Stage{{Chip: &spec.Chip{Label: "Run"}}}}}}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "later.go"), []byte("package main\nfunc Later() {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	report := Review(context.Background(), s, root, m.Ranked(), m.Source())
	if len(report.Findings) != 0 {
		t.Fatalf("review drifted from capture: %#v", report.Findings)
	}
}

func capturedReviewSource(t *testing.T, root string) *ranking.GoSource {
	t.Helper()
	source, err := ranking.NewGoSource(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	return source
}
