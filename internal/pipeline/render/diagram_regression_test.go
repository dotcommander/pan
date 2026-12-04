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

func TestDiagramForkBranchStyles(t *testing.T) {
	t.Parallel()
	fork := &spec.Fork{Gate: "Save?", Branches: []spec.Branch{
		{Condition: "yes", Label: "Save", Style: spec.ChipStyleIO, Wide: true, SourceFile: "save.go", SourceLine: 7},
		{Condition: "no", Label: "Skip", Style: spec.ChipStyleGate},
	}}
	s := &spec.Spec{Phases: []spec.Phase{{Name: "Write", Stages: []spec.Stage{{Fork: fork}}}}}
	html, err := render.ToBytes(s, "/repo")
	require.NoError(t, err)
	require.Contains(t, string(html), `class="chip-link chip io wide" href="vscode://file//repo/save.go:7">Save</a>`)
	require.Contains(t, string(html), `class="chip gate">Skip</div>`)
}
