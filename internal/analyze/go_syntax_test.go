package analyze

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/dotcommander/pan/internal/config"
)

func TestCaptureGoPreservesFlowCoverageBeyondOrdinaryBudgets(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	for path, source := range map[string]string{
		"go.mod": "module example.org/flow\n",
		"a.go":   "package flow\nfunc A() {}\n",
		"b.go":   "package flow\nfunc B() {}\n",
	} {
		if err := os.WriteFile(filepath.Join(root, path), []byte(source), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cfg := config.Default()
	cfg.MaxFiles, cfg.MaxNodes, cfg.MaxTotalBytes = 1, 1, 1
	ordinary, err := Capture(context.Background(), root, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(ordinary.Files) != 0 || ordinary.Status.Complete {
		t.Fatal("ordinary byte bound was bypassed")
	}
	flow, err := CaptureGo(context.Background(), root, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(flow.Files) != 3 || flow.GoSyntax.ParseCount != 2 || len(flow.Symbols) != 0 || len(flow.Edges) != 0 || len(flow.GoSyntax.Files["a.go"].Decls) != 1 || len(flow.GoSyntax.Files["b.go"].Decls) != 1 || !flow.Status.Complete {
		t.Fatalf("flow lost source to ordinary budgets: files=%d parses=%d symbols=%d status=%#v", len(flow.Files), flow.GoSyntax.ParseCount, len(flow.Symbols), flow.Status)
	}
}

func TestFlowStampWalkerPrunesExcludedDirectories(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	nested := filepath.Join(root, "nested")
	for _, name := range []string{".hidden", "vendor", "node_modules", "testdata", "source"} {
		if err := os.MkdirAll(filepath.Join(nested, name), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	entries, err := os.ReadDir(nested)
	if err != nil {
		t.Fatal(err)
	}
	snap, err := CaptureGo(context.Background(), root, config.Default())
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Directories) != 2 || snap.Directories[0] != "nested" || snap.Directories[1] != "nested/source" {
		t.Fatalf("captured directories = %v", snap.Directories)
	}
	walker := stampWalker{root: root, goProjection: true, stamps: map[string]FileStamp{}}
	for _, entry := range entries {
		err := walker.visit(context.Background(), filepath.Join(nested, entry.Name()), entry, nil)
		if entry.Name() == "source" {
			if err != nil {
				t.Fatalf("source directory pruned: %v", err)
			}
		} else if !errors.Is(err, filepath.SkipDir) {
			t.Fatalf("excluded directory %s traversal allowed: %v", entry.Name(), err)
		}
	}
}
