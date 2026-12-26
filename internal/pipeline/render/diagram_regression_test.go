package render_test

import (
	"testing"

	"github.com/dotcommander/pan/internal/pipeline/render"
	"github.com/dotcommander/pan/internal/pipeline/spec"
	"github.com/stretchr/testify/require"
)

func TestDiagramRejectsOmittedLoopPhase(t *testing.T) {
	t.Parallel()
	s := &spec.Spec{
		Phases: []spec.Phase{{Name: "Build"}, {Name: "Publish"}},
		Loop:   &spec.Loop{BodyPhases: []string{"Build"}},
	}
	html, err := render.ToBytes(s, "")
	require.ErrorContains(t, err, `phase "Publish"`)
	require.Empty(t, html)
}

func TestDiagramRejectsContradictoryLoopScope(t *testing.T) {
	t.Parallel()
	s := &spec.Spec{
		Phases: []spec.Phase{{Name: "Build", Scope: spec.PhaseScopeOnceAfter}},
		Loop:   &spec.Loop{BodyPhases: []string{"Build"}},
	}
	html, err := render.ToBytes(s, "")
	require.ErrorContains(t, err, `has scope "once-after" but loop assigns it "per-iteration"`)
	require.Empty(t, html)
}

func TestDiagramForkBranchStyles(t *testing.T) {
	t.Parallel()
	fork := &spec.Fork{Gate: "Save?", Branches: []spec.Branch{
		{Condition: "yes", Label: "Save", Style: spec.ChipStyleIO, Wide: true, SourceFile: "save.go", SourceLine: 7},
		{Condition: "no", Label: "Skip", Style: spec.ChipStyleGate},
	}}
	s := &spec.Spec{Phases: []spec.Phase{{Name: "Write", Stages: []spec.Stage{
		{Fork: fork},
		{Fanout: &spec.Fanout{Gate: "Dispatch", Targets: []spec.Target{{Label: "Worker"}}}},
		{Chip: &spec.Chip{Label: "Input", Style: spec.ChipStyleIO}},
	}}}}
	html, err := render.ToBytes(s, "/repo")
	require.NoError(t, err)
	require.Contains(t, string(html), `class="chip-link chip io wide" href="vscode://file//repo/save.go:7"><span class="chip-kind">I/O</span>Save</a>`)
	require.Contains(t, string(html), `class="chip gate"><span class="chip-kind">Gate</span>Skip</div>`)
	require.Contains(t, string(html), `class="chip gate"><span class="chip-kind">Gate</span>Save?</div>`)
	require.Contains(t, string(html), `class="chip gate"><span class="chip-kind">Gate</span>Dispatch</div>`)
	require.Contains(t, string(html), `class="chip io"><span class="chip-kind">I/O</span>Input</div>`)
	require.Contains(t, string(html), `body > p[role="status"]`)
}
