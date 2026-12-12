package render_test

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dotcommander/pan/internal/pipeline/render"
	"github.com/dotcommander/pan/internal/pipeline/spec"
)

func TestRender_Minimal(t *testing.T) {
	t.Parallel()
	s, err := spec.Load(filepath.Join("..", "..", "..", "testdata", "minimal.yaml"))
	require.NoError(t, err)

	outPath := filepath.Join(t.TempDir(), "out", "minimal.html")
	err = render.Render(s, outPath, "")
	require.NoError(t, err)

	data, err := os.ReadFile(outPath)
	require.NoError(t, err)
	body := string(data)

	require.Contains(t, body, "Minimal")
	require.Contains(t, body, "Only")
	require.Contains(t, body, "in")
	require.Contains(t, body, "out")
}

func TestRender_Paper(t *testing.T) {
	t.Parallel()
	s, err := spec.Load(filepath.Join("..", "..", "..", "testdata", "paper.yaml"))
	require.NoError(t, err)

	outPath := filepath.Join(t.TempDir(), "paper.html")
	err = render.Render(s, outPath, "")
	require.NoError(t, err)

	data, err := os.ReadFile(outPath)
	require.NoError(t, err)
	body := string(data)

	// All 6 phase names present
	require.Contains(t, body, "Ingest")
	require.Contains(t, body, "Filter")
	require.Contains(t, body, "Dedupe")
	require.Contains(t, body, "Rank &amp; Select")
	require.Contains(t, body, "Polish")
	require.Contains(t, body, "Emit")

	// Fork and fanout blocks present
	require.Contains(t, body, "fork-branches")
	require.Contains(t, body, "fanout")
}

func TestRender_External(t *testing.T) {
	t.Parallel()
	s := &spec.Spec{
		Title: "External Test",
		Phases: []spec.Phase{{
			Name: "Scoring",
			Kind: "Pass",
			Stages: []spec.Stage{
				{Chip: &spec.Chip{Label: "prep"}},
				{External: &spec.External{
					Label: "Python scorer",
					Kind:  "subprocess",
					Note:  "scoring.py",
				}},
			},
		}},
	}
	outPath := filepath.Join(t.TempDir(), "ext.html")
	require.NoError(t, render.Render(s, outPath, ""))
	data, err := os.ReadFile(outPath)
	require.NoError(t, err)
	body := string(data)
	require.Contains(t, body, "chip--external")
	require.Contains(t, body, "Python scorer")
	require.Contains(t, body, "subprocess")
	require.Contains(t, body, "scoring.py")
}

func TestRender_Dispatcher(t *testing.T) {
	t.Parallel()
	s, err := spec.Load(filepath.Join("..", "..", "..", "testdata", "dispatcher.yaml"))
	require.NoError(t, err)

	outPath := filepath.Join(t.TempDir(), "dispatcher.html")
	err = render.Render(s, outPath, "")
	require.NoError(t, err)

	data, err := os.ReadFile(outPath)
	require.NoError(t, err)
	body := string(data)

	// Two command lanes must be present (count <section class="command-lane"> tags, not CSS occurrences)
	require.Equal(t, 2, strings.Count(body, `class="command-lane"`), "expected 2 command-lane sections")

	// Both command names must appear
	require.Contains(t, body, ">foo<")
	require.Contains(t, body, ">bar<")

	// Prelude phase (Boot) must also render
	require.Contains(t, body, "Boot")
}

func TestRender_ContainsBaselineFixes(t *testing.T) {
	t.Parallel()
	s, err := spec.Load(filepath.Join("..", "..", "..", "testdata", "paper.yaml"))
	require.NoError(t, err)

	outPath := filepath.Join(t.TempDir(), "fixes.html")
	err = render.Render(s, outPath, "")
	require.NoError(t, err)

	data, err := os.ReadFile(outPath)
	require.NoError(t, err)
	body := string(data)

	// FIX1: fanout uses responsive grid
	require.Contains(t, body, "repeat(auto-fill, minmax(min(160px, 100%), 1fr))")

	// FIX2: boot chip uses WCAG AA contrast colour
	require.Contains(t, body, "#a8b4c0")

	// FIX3: dead padding-left line from baseline is gone
	require.NotContains(t, body, "padding-left: 48px")

	// FIX4: narrow screens retain a readable phase body and stacked stores.
	require.Contains(t, body, "@media (max-width: 600px)")
	require.Contains(t, body, "grid-template-columns: 56px minmax(0, 1fr)")
	require.Contains(t, body, "flex-direction: column")
}

func TestRender_VybeLoop(t *testing.T) {
	t.Parallel()
	s, err := spec.Load(filepath.Join("..", "..", "..", "testdata", "vybe.yaml"))
	require.NoError(t, err)

	outPath := filepath.Join(t.TempDir(), "vybe.html")
	err = render.Render(s, outPath, "")
	require.NoError(t, err)

	data, err := os.ReadFile(outPath)
	require.NoError(t, err)
	body := string(data)

	// Loop container and loop badge rendered
	require.Contains(t, body, "loop-container")
	require.Contains(t, body, "loop-badge")
	require.Contains(t, body, "opts.maxTasks")
	require.Contains(t, body, "circuit breaker tripped")

	// Phase scope pills rendered
	require.Contains(t, body, "scope-pill scope-once-before")
	require.Contains(t, body, "scope-pill scope-per-iteration")
	require.Contains(t, body, "scope-pill scope-once-after")

	// All phases present
	require.Contains(t, body, "Boot")
	require.Contains(t, body, "Claim")
	require.Contains(t, body, "Dispatch")
	require.Contains(t, body, "Resolve")
	require.Contains(t, body, "Record")
}

func TestRenderStoreAccessAndNotes(t *testing.T) {
	t.Parallel()
	s := &spec.Spec{Title: "Access", Stores: []spec.Store{{
		Name: "state",
		Writers: []spec.Writer{
			{Stage: "reader", Access: "r", Note: "reads <snapshot>"},
			{Stage: "writer", Access: "w", Note: "writes snapshot"},
			{Stage: "updater", Access: "r/w", Note: "updates snapshot"},
			{Stage: "logger", Access: "append", Note: "adds event"},
			{Stage: "legacy"},
		},
	}}}
	data, err := render.ToBytes(s, "")
	require.NoError(t, err)
	body := string(data)
	for _, row := range []string{
		"<div>read by <code>reader</code> (reads &lt;snapshot&gt;)</div>",
		"<div>written by <code>writer</code> (writes snapshot)</div>",
		"<div>read &amp; written by <code>updater</code> (updates snapshot)</div>",
		"<div>appended by <code>logger</code> (adds event)</div>",
		"<div>written by <code>legacy</code></div>",
	} {
		require.Contains(t, body, row)
	}
}

func TestAllPipelinePagesDeclareDeviceViewport(t *testing.T) {
	t.Parallel()
	viewport := `<meta name="viewport" content="width=device-width, initial-scale=1">`
	data, err := render.ToBytes(&spec.Spec{Title: "Diagram"}, "")
	require.NoError(t, err)
	require.Contains(t, string(data), viewport)
	var index, collection bytes.Buffer
	require.NoError(t, render.Index(nil, &index))
	require.NoError(t, render.Collection(spec.CollectionSummary{Name: "Collection"}, &collection))
	require.Contains(t, index.String(), viewport)
	require.Contains(t, collection.String(), viewport)
}

func TestPhaseCardsPreserveContentAndOrdinals(t *testing.T) {
	t.Parallel()
	phase := func(name string) spec.Phase {
		return spec.Phase{
			Name: name, Kind: spec.PhaseKindAnalyze, Description: "inspect input",
			Scope: spec.PhaseScopeOnceBefore, Sources: []string{"disk"},
			Files: []string{"a.go", "b.go"}, TruncatedCount: 7,
			Stages: []spec.Stage{
				{Chip: &spec.Chip{Label: "read", SourceFile: "a.go", SourceLine: 9}},
				{Fork: &spec.Fork{Gate: "ready", Branches: []spec.Branch{{Condition: "yes", Label: "parse"}}}},
				{Fanout: &spec.Fanout{Gate: "dispatch", Targets: []spec.Target{{Flag: "go", Label: "worker"}}}},
				{External: &spec.External{Label: "service", Kind: "http"}},
			},
		}
	}
	for _, loop := range []bool{false, true} {
		t.Run(fmt.Sprintf("loop=%t", loop), func(t *testing.T) {
			t.Parallel()
			s := &spec.Spec{
				Title: "Cards", Phases: []spec.Phase{phase("Before"), phase("Body"), phase("After")},
				Commands: []spec.Command{{Name: "inspect", Phases: []spec.Phase{phase("Command first"), phase("Command second")}}},
			}
			if loop {
				s.Phases[1].Scope = spec.PhaseScopePerIteration
				s.Phases[2].Scope = spec.PhaseScopeOnceAfter
				s.Loop = &spec.Loop{PrePhases: []string{"Before"}, BodyPhases: []string{"Body"}, PostPhases: []string{"After"}}
			}
			data, err := render.ToBytes(s, "/repo")
			require.NoError(t, err)
			cards := regexp.MustCompile(`(?s)<section class="phase">.*?</section>`).FindAllString(string(data), -1)
			require.Len(t, cards, 5)
			for i, name := range []string{"Before", "Body", "After", "Command first", "Command second"} {
				ordinal := i + 1
				if i >= 3 {
					ordinal = i - 2
				}
				require.Contains(t, cards[i], fmt.Sprintf(`data-num="%d"`, ordinal))
				require.Contains(t, cards[i], name+" — inspect input")
				scope := "once-before"
				if loop && i < 3 {
					scope = []string{"once-before", "per-iteration", "once-after"}[i]
				}
				for _, content := range []string{"Analyze", "scope-pill scope-" + scope, "vscode://file//repo/a.go:9", "fork-branches", "dispatch", "worker", "chip--external", "service", "disk", "+7 more", "a.go · b.go"} {
					require.Contains(t, cards[i], content)
				}
			}
			require.Equal(t, 3, strings.Count(string(data), `<div class="phase-gap"></div>`))
		})
	}
}
