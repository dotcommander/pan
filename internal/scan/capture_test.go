package scan

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/dotcommander/pan/internal/analyze"
	"github.com/dotcommander/pan/internal/config"
)

func TestSourceReportsUseCapturedBytes(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"go.mod":    "module example.com/capture\n",
		"main.go":   "package main\nimport \"os\"\nfunc main() { os.Getenv(\"CAPTURE_KEY\"); panic(\"captured\") }\n",
		"README.md": "filesystem data storage\n",
	})
	snap, err := analyze.Build(t.Context(), root, config.Default())
	if err != nil {
		t.Fatal(err)
	}
	want, err := ReviewSources(t.Context(), snap, ReviewSourceOptions{})
	if err != nil {
		t.Fatal(err)
	}
	inventory, err := Inventory(t.Context(), snap, "filesystem", 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"main.go", "go.mod", "README.md"} {
		if err := os.Remove(filepath.Join(root, path)); err != nil {
			t.Fatal(err)
		}
	}
	got, err := ReviewSources(t.Context(), snap, ReviewSourceOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("reports changed after source deletion\n got %#v\nwant %#v", got, want)
	}
	gotInventory, err := Inventory(t.Context(), snap, "filesystem", 0)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotInventory, inventory) {
		t.Fatalf("inventory changed after source deletion: %#v", gotInventory)
	}
	filtered := snap
	filtered.Files = nil
	reports, err := ReviewSources(t.Context(), filtered, ReviewSourceOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(reports.Risks.Files)+len(reports.Surface.Files)+len(reports.Effects.Files) != 0 {
		t.Fatal("extra captured files escaped admitted selection")
	}
}

func TestSourceReportsRejectMissingCapture(t *testing.T) {
	t.Parallel()
	snap := analyze.Snapshot{Files: []analyze.File{{Path: "a.go", Language: analyze.LanguageGo}}, Captured: map[string][]byte{}}
	if _, err := Surface(t.Context(), snap, 0); err == nil || !strings.Contains(err.Error(), "captured source") {
		t.Fatalf("missing capture error = %v", err)
	}
	snap.Captured["a.go"] = nil
	if _, err := Surface(t.Context(), snap, 0); err != nil {
		t.Fatalf("empty capture: %v", err)
	}
}
