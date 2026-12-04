package scan

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/dotcommander/pan/internal/pipeline/spec"
	"github.com/stretchr/testify/require"

	"github.com/dotcommander/pan/internal/ranking"
)

func TestComputeCoverageCountsUtilityNamedProductionFiles(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	path := filepath.Join(root, "helpers.go")
	require.NoError(t, os.WriteFile(path, []byte("package example\n"), 0o600))
	ranked := []ranking.GoRankedFile{{GoFileSymbols: &ranking.GoFileSymbols{
		Path:     "helpers.go",
		Language: literalGo,
	}}}
	phases := []spec.Phase{{Name: "Helpers", Files: []string{"helpers.go"}}}

	coverage := computeCoverage(ranked, phases, root, scanMaxFileSize, testSource(t, root))
	require.Equal(t, 1, coverage.Total)
	require.Equal(t, 1, coverage.Represented)
}
