package serve

import (
	"context"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLiveReloadConnectivity(t *testing.T) {
	t.Parallel()
	chrome := os.Getenv("PAN_TEST_CHROME")
	if testing.Short() || chrome == "" {
		t.Skip("requires PAN_TEST_CHROME and integration tests")
	}
	fixture, err := os.ReadFile("testdata/live_reload.js")
	if err != nil {
		t.Fatal(err)
	}
	html := `<!doctype html><body><output>pending</output><script>` + string(fixture) + `</script></body>`
	page := newServedPage([]byte(html), "")
	dir := t.TempDir()
	path := filepath.Join(dir, "reload.html")
	if err := os.WriteFile(path, page.body, 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	t.Cleanup(cancel)
	target := url.URL{Scheme: "file", Path: filepath.ToSlash(path)}
	cmd := exec.CommandContext(ctx, chrome, "--headless", "--disable-background-networking", "--no-first-run",
		"--user-data-dir="+filepath.Join(dir, "profile"), "--dump-dom", target.String())
	output, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	_, result, ok := strings.Cut(string(output), "<output>")
	message, _, _ := strings.Cut(result, "</output>")
	if !ok || message != "passed" {
		t.Fatalf("live reload result: %q", message)
	}
}
