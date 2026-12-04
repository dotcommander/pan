package ranking

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dotcommander/pan/internal/analyze"
	"github.com/dotcommander/pan/internal/cache"
	"github.com/dotcommander/pan/internal/config"
)

func TestGoProjectionRetainsFreshAndCachedSyntax(t *testing.T) {
	t.Parallel()
	for _, cached := range []bool{false, true} {
		t.Run(map[bool]string{false: "fresh", true: "cache"}[cached], func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			for path, contents := range map[string]string{
				"go.mod": "module example.org/captured\n\ngo 1.25\n",
				"a.go":   "package captured\n// First documents a declaration.\nfunc First(a, b int) (int, error) { return a, nil }\nfunc Second() {}\n",
				"b.go":   "package captured\nfunc Third() {}\n",
			} {
				if err := os.WriteFile(filepath.Join(root, path), []byte(contents), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			ctx := context.Background()
			cfg := config.Default()
			cfg.MaxNodes = 1
			snap, err := analyze.Capture(ctx, root, cfg)
			if err != nil {
				t.Fatal(err)
			}
			if cached {
				dir := t.TempDir()
				if _, err := cache.Store(dir, root, cfg, snap, snap.Stamps()); err != nil {
					t.Fatal(err)
				}
				snap, _, err = cache.LoadValidated(ctx, root, dir, cfg)
				if err != nil {
					t.Fatal(err)
				}
			}
			if snap.GoSyntax.ParseCount != 2 {
				t.Fatalf("parse count = %d, want 2", snap.GoSyntax.ParseCount)
			}
			if err := os.Remove(filepath.Join(root, "a.go")); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root, "b.go"), []byte("package replacement\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module replacement\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			m := NewGoSnapshot(snap, GoConfig{})
			if err := m.Build(ctx); err != nil {
				t.Fatal(err)
			}
			files := m.Ranked()
			if len(files) != 2 || len(files[0].Symbols) != 2 || len(files[1].Symbols) != 1 {
				t.Fatalf("graph budget lost projected declarations: %#v", files)
			}
			if files[0].ImportPath != "example.org/captured" || files[1].Package != "captured" {
				t.Fatalf("projection observed live source: %#v", files)
			}
			first := files[0].Symbols[0]
			if first.Name != "First" || first.ParamCount != 2 || first.ResultCount != 2 || first.Doc != "First documents a declaration." {
				t.Fatalf("declaration metadata = %#v", first)
			}
			if m.Source().FileSet != snap.GoSyntax.FileSet || snap.GoSyntax.ParseCount != 2 {
				t.Fatal("projection rebuilt syntax")
			}
			t.Logf("%s snapshot projected 2 admitted Go files with %d syntax parses", t.Name(), snap.GoSyntax.ParseCount)
		})
	}
}

func TestGoProjectionAdmittedCoverage(t *testing.T) {
	t.Parallel()
	snap := analyze.Snapshot{Captured: map[string][]byte{
		"empty.go": {}, "bad.go": []byte("broken"), "large.go": []byte("package large\n"), "hidden.go": []byte("package hidden\n"),
	}, Files: []analyze.File{
		{Path: "empty.go", Language: "go"}, {Path: "bad.go", Language: "go", Size: 6}, {Path: "large.go", Language: "go", Size: 14},
	}}
	m := NewGoSnapshot(snap, GoConfig{MaxFileSize: 10})
	if err := m.Build(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(m.Ranked()) != 0 || len(m.Skipped()) != 3 || len(m.Source().Paths()) != 3 {
		t.Fatalf("coverage ranked=%d skipped=%v paths=%v", len(m.Ranked()), m.Skipped(), m.Source().Paths())
	}
	if data, err := m.Source().ReadFile("empty.go"); err != nil || len(data) != 0 {
		t.Fatalf("empty capture missing: %v", err)
	}
	snap.Files = append(snap.Files, analyze.File{Path: "missing.go", Language: "go"})
	if err := NewGoSnapshot(snap, GoConfig{}).Build(context.Background()); err == nil {
		t.Fatal("missing capture was accepted")
	}
}

func TestGoCaptureReadsOnlyEligibleSource(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	for path, data := range map[string]string{
		"go.mod":                     "module example.org/flow\n",
		"a.go":                       "package a\nfunc A() {}\n",
		"asset.bin":                  strings.Repeat("asset", 100),
		"nested/.hidden/secret.go":   "package secret\n",
		"nested/vendor/external.go":  "package external\n",
		"nested/testdata/fixture.go": "package fixture\n",
		"large.go":                   "package large\n" + strings.Repeat("// padding\n", 10),
	} {
		full := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	m := NewGo(root, GoConfig{MaxFileSize: 32})
	if err := m.Build(context.Background()); err != nil {
		t.Fatal(err)
	}
	if m.Source().ParseCount() != 1 || len(m.Ranked()) != 1 {
		t.Fatalf("excluded or over-cap files parsed: parses=%d ranked=%d", m.Source().ParseCount(), len(m.Ranked()))
	}
	if got := m.Skipped(); len(got) != 1 || got[0] != "large.go" {
		t.Fatalf("coverage skips=%v", got)
	}
	if size, ok := m.Source().FileSize("asset.bin"); !ok || size != 500 {
		t.Fatalf("asset inventory size=%d present=%v", size, ok)
	}
	if _, err := m.Source().ReadFile("asset.bin"); err == nil {
		t.Fatal("arbitrary asset bytes were captured")
	}
	for _, path := range m.Source().Paths() {
		if strings.Contains(path, "secret") || strings.Contains(path, "external") || strings.Contains(path, "fixture") {
			t.Fatalf("excluded path entered inventory: %s", path)
		}
	}
}
