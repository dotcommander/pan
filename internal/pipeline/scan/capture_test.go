package scan

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/dotcommander/pan/internal/analyze"
	"github.com/dotcommander/pan/internal/cache"
	"github.com/dotcommander/pan/internal/config"
	"github.com/dotcommander/pan/internal/ranking"
)

func TestScanIndexRetainsCapturedSource(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	write := func(path, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, path), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", "module example.test/captured\n")
	write("main.go", `package main
import _ "embed"
//go:embed asset.txt
var Asset string
// Execute processes the captured input.
func Execute() {
 println("captured")
 println(Asset)
 println("ready")
}
func main() { Execute() }
`)
	write("helper.go", "package main\nfunc Helper() {}\n")
	write("asset.txt", "captured asset")
	index := ranking.NewGo(root, ranking.GoConfig{})
	if err := index.Build(context.Background()); err != nil {
		t.Fatal(err)
	}
	before, err := ScanIndex(context.Background(), index, Config{})
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	snap, err := analyze.Capture(t.Context(), root, cfg)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if _, err := cache.Store(dir, root, cfg, snap, snap.Stamps()); err != nil {
		t.Fatal(err)
	}
	snap, _, err = cache.LoadValidated(t.Context(), root, dir, cfg)
	if err != nil {
		t.Fatal(err)
	}
	cached := ranking.NewGoSnapshot(snap, ranking.GoConfig{})
	write("main.go", "package replacement\nfunc Changed() {}\n")
	write("go.mod", "module example.test/replacement\n")
	if err := os.Remove(filepath.Join(root, "helper.go")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(root, "asset.txt")); err != nil {
		t.Fatal(err)
	}
	for name, projection := range map[string]*ranking.GoMap{"fresh": index, "validated cache": cached} {
		after, err := ScanIndex(t.Context(), projection, Config{})
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(before, after) {
			t.Fatalf("%s flow changed after capture\nbefore %#v\nafter %#v", name, before, after)
		}
		if got := projection.Source().ParseCount(); got != 2 {
			t.Fatalf("%s syntax parses = %d, want 2", name, got)
		}
	}

}

func testSource(t *testing.T, root string) *ranking.GoSource {
	t.Helper()
	if _, err := os.Stat(root); os.IsNotExist(err) {
		root = t.TempDir()
	}
	source, err := ranking.NewGoSource(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	return source
}
