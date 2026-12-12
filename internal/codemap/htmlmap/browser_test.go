package htmlmap

import (
	"bytes"
	"context"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"testing"
	"time"

	"github.com/dotcommander/pan/internal/codemap"
)

// Set PAN_TEST_CHROME to a Chromium executable to exercise the offline map.
func TestOfflineBrowserInteractions(t *testing.T) {
	chrome := os.Getenv("PAN_TEST_CHROME")
	if chrome == "" {
		t.Skip("set PAN_TEST_CHROME to run the browser interaction test")
	}
	files := []codemap.StructuredFile{{Path: "a.go"}, {Path: "b.go"}, {Path: "dep/c.go"}, {Path: "loop/d.go"}}
	for i := 1; i <= 301; i++ {
		files[0].Symbols = append(files[0].Symbols, codemap.StructuredSymbol{
			Name: fmt.Sprintf("Function%d", i), Line: i, Kind: "func", Exported: true,
		})
	}
	files[1].Symbols = []codemap.StructuredSymbol{
		{Name: "OtherExport", Line: 1, Kind: "func", Exported: true},
		{Name: "privateHelper", Line: 2, Kind: "func"},
	}
	env := fixture()
	env.Result = artifact{ArtifactSchemaVersion: 1, Kind: "html-map",
		Map: codemap.StructuredOutput{SchemaVersion: 2, Files: files},
		Graph: graph{SchemaVersion: 1, Nodes: []graphNode{
			{ID: "a", Directory: ".", Language: "go", FilePaths: []string{"a.go", "b.go"}},
			{ID: "b", Directory: "dep", Language: "go", FilePaths: []string{"dep/c.go"}},
			{ID: "c", Directory: "loop", Language: "go", FilePaths: []string{"loop/d.go"}},
		}, Edges: []graphEdge{{From: "a", To: "b"}, {From: "c", To: "c"}}},
	}
	page, err := Render(env)
	if err != nil {
		t.Fatal(err)
	}
	script, err := os.ReadFile("testdata/browser.js")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "map.html")
	page = bytes.Replace(page, []byte("</body>"), []byte("<script>"+string(script)+"</script></body>"), 1)
	if err := os.WriteFile(path, page, 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	target := url.URL{Scheme: "file", Path: filepath.ToSlash(path)}
	cmd := exec.CommandContext(ctx, chrome, "--headless", "--disable-background-networking", "--no-first-run",
		"--user-data-dir="+filepath.Join(dir, "profile"), "--dump-dom", target.String())
	output, err := cmd.Output()
	if err != nil {
		t.Fatalf("headless browser: %v", err)
	}
	result := regexp.MustCompile(`<output id="result">([^<]*)</output>`).FindSubmatch(output)
	if len(result) != 2 {
		t.Fatal("browser produced no test result")
	}
	if string(result[1]) != "passed" {
		t.Fatal(string(result[1]))
	}
}
