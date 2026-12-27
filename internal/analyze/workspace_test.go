package analyze

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/dotcommander/pan/internal/config"
)

func TestWorkspaceCaptureExcludesWorkScratchDir(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	workDir := filepath.Join(root, ".work", "scratch")
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// Populate .work with more files than MaxFiles so failing to exclude it
	// would crowd out the real Go file or trigger truncation.
	for _, name := range []string{"a.go", "b.go", "c.go", "d.go"} {
		if err := os.WriteFile(filepath.Join(workDir, name), []byte("package scratch\nfunc Noise() {}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	target := filepath.Join(root, "real.go")
	if err := os.WriteFile(target, []byte("package real\nfunc Target() {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ws := Workspace{Config: config.Config{
		MaxFiles:        2,
		MaxFileBytes:    4096,
		MaxTotalBytes:   16384,
		MaxNodes:        100,
		MaxInstructions: 5,
		OutputBudget:    4096,
		CommandTimeout:  time.Second,
	}}
	snap, err := ws.Capture(context.Background(), root)
	if err != nil {
		t.Fatalf("ws.Capture() error = %v", err)
	}
	foundReal := false
	for _, f := range snap.Files {
		if f.Path == "real.go" {
			foundReal = true
		}
		if filepath.Dir(f.Path) == ".work/scratch" {
			t.Fatalf("captured excluded .work file %q", f.Path)
		}
	}
	if !foundReal {
		t.Fatalf("expected real.go to be captured, got files=%+v", snap.Files)
	}
	if snap.Status.Snapshot == nil || snap.Status.Snapshot.Source != "live" || snap.Status.Snapshot.Freshness != "verified_at_start" {
		t.Fatalf("unexpected snapshot status metadata: %+v", snap.Status.Snapshot)
	}
}
