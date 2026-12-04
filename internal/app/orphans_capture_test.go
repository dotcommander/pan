package app

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/dotcommander/pan/internal/analyze"
	"github.com/dotcommander/pan/internal/config"
)

func TestOrphanWorkspaceFreshRejectsChangedOrMissingCapture(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	name := filepath.Join(root, "sample.go")
	original := []byte("package sample\nfunc Exported() {}\n")
	if err := os.WriteFile(name, original, 0o600); err != nil {
		t.Fatal(err)
	}
	snap := analyze.Snapshot{Root: root, Files: []analyze.File{{Path: "sample.go", Language: analyze.LanguageGo}}, Captured: map[string][]byte{"sample.go": original}}
	if !orphanWorkspaceFresh(context.Background(), snap, config.Default()) {
		t.Fatal("matching capture was rejected")
	}
	if err := os.WriteFile(name, []byte("package changed\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if orphanWorkspaceFresh(context.Background(), snap, config.Default()) {
		t.Fatal("changed workspace accepted")
	}
	if err := os.Remove(name); err != nil {
		t.Fatal(err)
	}
	if orphanWorkspaceFresh(context.Background(), snap, config.Default()) {
		t.Fatal("missing workspace file accepted")
	}
	snap.Captured = nil
	if orphanWorkspaceFresh(context.Background(), snap, config.Default()) {
		t.Fatal("missing capture accepted")
	}
}

func TestOrphanWorkspaceFreshRejectsModuleChanges(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module changed\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	snap := analyze.Snapshot{Root: root, Files: []analyze.File{{Path: "go.mod"}}, Captured: map[string][]byte{"go.mod": []byte("module original\n")}}
	if orphanWorkspaceFresh(context.Background(), snap, config.Default()) {
		t.Fatal("changed module accepted")
	}
}

func TestOrphanWorkspaceFreshDetectsAddedSourceAndHonorsExclusions(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name      string
		path      string
		exclude   []string
		wantFresh bool
	}{
		{name: "added source", path: "usage.go"},
		{name: "oversized addition", path: "huge.go"},
		{name: "added module", path: "go.mod"},
		{name: "added workspace", path: "go.work"},
		{name: "excluded source", path: "ignored/usage.go", exclude: []string{"ignored"}, wantFresh: true},
		{name: "unrelated addition", path: "notes.txt", wantFresh: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			cfg := config.Default()
			cfg.Exclude = append(cfg.Exclude, test.exclude...)
			cfg.MaxFileBytes = 64
			original := []byte("package sample\nfunc Exported() {}\n")
			if err := os.WriteFile(filepath.Join(root, "sample.go"), original, 0o600); err != nil {
				t.Fatal(err)
			}
			snap, err := analyze.Capture(context.Background(), root, cfg)
			if err != nil {
				t.Fatal(err)
			}
			added := filepath.Join(root, filepath.FromSlash(test.path))
			if err := os.MkdirAll(filepath.Dir(added), 0o700); err != nil {
				t.Fatal(err)
			}
			content := []byte("package sample\nvar _ = Exported\n")
			if test.name == "oversized addition" {
				content = make([]byte, 1024)
			}
			if err := os.WriteFile(added, content, 0o600); err != nil {
				t.Fatal(err)
			}
			if got := orphanWorkspaceFresh(context.Background(), snap, cfg); got != test.wantFresh {
				t.Fatalf("freshness = %v, want %v", got, test.wantFresh)
			}
		})
	}
}

func TestStaleOrphansSuppressNegativeCandidates(t *testing.T) {
	t.Parallel()
	for _, change := range []string{"rewrite", "delete", "add", "replace with symlink", "module rewrite"} {
		t.Run(change, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			file := filepath.Join(root, "sample.go")
			for name, content := range map[string]string{"sample.go": "package sample\nfunc Exported() {}\n", "go.mod": "module sample\n"} {
				if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			cfg := config.Default()
			snap, err := analyze.Capture(context.Background(), root, cfg)
			if err != nil {
				t.Fatal(err)
			}
			snap.Status.Snapshot = &analyze.SnapshotInfo{Freshness: "verified_at_start"}
			switch change {
			case "rewrite":
				info, err := os.Stat(file)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(file, []byte("package sample\nfunc Replaced() {}\n"), 0o600); err != nil {
					t.Fatal(err)
				}
				if err := os.Chtimes(file, info.ModTime(), info.ModTime()); err != nil {
					t.Fatal(err)
				}
			case "delete", "replace with symlink":
				if err := os.Remove(file); err != nil {
					t.Fatal(err)
				}
				if change == "replace with symlink" {
					if err := os.Symlink("go.mod", file); err != nil {
						t.Fatal(err)
					}
				}
			case "add":
				if err := os.WriteFile(filepath.Join(root, "usage.go"), []byte("package sample\nvar _ = Exported\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			case "module rewrite":
				if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module changed\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			service := New(Deps{Config: cfg})
			returned, report, err := service.orphansFromSnapshot(context.Background(), snap, 0)
			if err != nil {
				t.Fatal(err)
			}
			if returned.Status.Complete || returned.Status.Snapshot.Freshness != "stale" || len(returned.Diagnostics) == 0 {
				t.Fatalf("stale snapshot not surfaced: %+v", returned.Status)
			}
			if len(report.ZeroRefs) > 0 || len(report.TestOnlyRefs) > 0 {
				t.Fatalf("stale negatives = %+v", report)
			}
			if !snap.Status.Complete || snap.Status.Snapshot.Freshness != "verified_at_start" {
				t.Fatal("original snapshot status was mutated")
			}
		})
	}
}
