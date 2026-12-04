package auditpacket

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/dotcommander/pan/internal/pipeline/storyboard"
	"github.com/dotcommander/pan/internal/ranking"
)

func TestAuditEvidenceSurvivesSourceReplacement(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	files := map[string]string{
		"go.mod":       "module example.com/captured\n",
		"package.json": "{}\n",
		"Makefile":     "",
		"main.go":      "package main\nimport \"os/exec\"\nfunc main(){exec.Command(\"captured-tool\")}\n",
	}
	for path, data := range files {
		if err := os.WriteFile(filepath.Join(root, path), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	source, err := ranking.NewGoSource(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	parses := source.ParseCount()
	sb := storyboard.Storyboard{ProjectName: "captured"}
	before := Build(t.Context(), sb, root, source, Options{})
	if before.Target.Module != "example.com/captured" {
		t.Fatalf("module = %q", before.Target.Module)
	}
	if want := []string{"go.mod", "package.json", "Makefile"}; !reflect.DeepEqual(before.Target.Manifests, want) {
		t.Fatalf("manifests = %v", before.Target.Manifests)
	}
	if len(before.Subprocesses) != 1 || before.Subprocesses[0].Command != "captured-tool" || before.Subprocesses[0].Evidence[0] != "main.go:3" {
		t.Fatalf("subprocesses = %#v", before.Subprocesses)
	}
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte("package main\nimport \"os/exec\"\nfunc main(){exec.Command(\"replacement-tool\")}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"go.mod", "package.json", "Makefile"} {
		if err := os.Remove(filepath.Join(root, path)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "Cargo.toml"), []byte("[package]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	after := Build(t.Context(), sb, root, source, Options{})
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("captured packet changed after source replacement\nbefore %#v\nafter %#v", before, after)
	}
	if err := os.Remove(filepath.Join(root, "main.go")); err != nil {
		t.Fatal(err)
	}
	deleted := Build(t.Context(), sb, root, source, Options{})
	if !reflect.DeepEqual(before, deleted) {
		t.Fatalf("captured packet changed after deletion: %#v", deleted)
	}
	if parses != 1 || source.ParseCount() != parses {
		t.Fatalf("syntax parses before=%d after=%d", parses, source.ParseCount())
	}
}
