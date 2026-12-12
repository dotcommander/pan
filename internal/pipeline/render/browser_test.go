package render_test

import (
	"context"
	"html"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dotcommander/pan/internal/pipeline/render"
	"github.com/dotcommander/pan/internal/pipeline/spec"
	"github.com/stretchr/testify/require"
)

// Use fixed iframe widths so the headless browser's minimum window size
// cannot silently bypass the mobile breakpoint.
func TestDiagramLongIdentifiers(t *testing.T) {
	t.Parallel()
	chrome := os.Getenv("PAN_TEST_CHROME")
	if chrome == "" {
		t.Skip("set PAN_TEST_CHROME to run the diagram layout test")
	}
	name := strings.Repeat("LoadRepositorySnapshot", 6)
	stages := []spec.Stage{
		{Chip: &spec.Chip{Label: name, Subtitle: name, SourceFile: "load.go", Style: spec.ChipStyleIO}},
		{Fork: &spec.Fork{Gate: name, Branches: []spec.Branch{
			{Condition: name, Label: name, Wide: true}, {Condition: "else", Label: "Skip"},
		}}},
		{Fanout: &spec.Fanout{Gate: name, Targets: []spec.Target{{Flag: name, Label: name, Sublabel: name}}}},
	}
	page, err := render.ToBytes(&spec.Spec{Phases: []spec.Phase{{Name: "Load", Stages: stages}}}, "/repo")
	require.NoError(t, err)
	doc := `<!doctype html><iframe srcdoc="` + html.EscapeString(string(page)) + `"></iframe>
<output>pending</output>
<script>
window.onload = () => {
  const frame = document.querySelector('iframe');
  const out = document.querySelector('output');
  const doc = frame.contentDocument;
  for (const width of [320, 601, 1024]) {
    frame.width = width;
    void frame.offsetWidth;
    if (doc.documentElement.clientWidth !== width || !doc.querySelector('.chip-link') ||
        !doc.querySelector('.branch') || !doc.querySelector('.target')) return;
    for (const el of doc.querySelectorAll('.phase, .phase-body, .chips, .chip, .sub, .branch, .cond, .target, .flag')) {
      if (el.scrollWidth > el.clientWidth + 1) {
        out.textContent = width + 'px overflow in ' + el.className;
        return;
      }
    }
  }
  out.textContent = 'passed';
};
</script>`
	dir := t.TempDir()
	path := filepath.Join(dir, "diagram.html")
	require.NoError(t, os.WriteFile(path, []byte(doc), 0o600))
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	target := url.URL{Scheme: "file", Path: filepath.ToSlash(path)}
	cmd := exec.CommandContext(ctx, chrome, "--headless", "--disable-background-networking", "--no-first-run",
		"--user-data-dir="+filepath.Join(dir, "profile"), "--dump-dom", target.String())
	output, err := cmd.Output()
	require.NoError(t, err)
	_, result, ok := strings.Cut(string(output), "<output>")
	require.True(t, ok)
	message, _, _ := strings.Cut(result, "</output>")
	require.Equal(t, "passed", message)
}
