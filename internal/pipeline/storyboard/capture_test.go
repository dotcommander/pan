package storyboard

import (
	"testing"

	"github.com/dotcommander/pan/internal/pipeline/spec"
	"github.com/dotcommander/pan/internal/ranking"
)

func buildFixture(t *testing.T, s *spec.Spec, root, warning string) Storyboard {
	t.Helper()
	var view *ranking.GoSource
	if root != "" {
		var err error
		view, err = ranking.NewGoSource(t.Context(), root)
		if err != nil {
			t.Fatal(err)
		}
	}
	return Build(s, view, warning)
}
