package scan

import (
	"path"
	"strings"

	"github.com/dotcommander/pan/internal/analyze"
	"github.com/dotcommander/pan/internal/repo"
)

// structuralRiskSignals carries graph and declaration evidence for one snapshot.
type structuralRiskSignals struct {
	module     string
	importedBy map[string]int
	dependsOn  map[string]int
	symbols    map[string]int
	signatures map[string]int
}

// structuralSignals derives per-file dependency and symbol counts from
// snapshot edges and symbols.
func structuralSignals(snap analyze.Snapshot) structuralRiskSignals {
	module, _ := snap.Source("go.mod")
	importPath := repo.ModulePathBytes(module)
	result := structuralRiskSignals{
		module:     importPath,
		importedBy: map[string]int{}, dependsOn: map[string]int{},
		symbols: map[string]int{}, signatures: map[string]int{},
	}
	importsPerFile := map[string]map[string]struct{}{}
	for _, edge := range snap.Edges {
		if edge.Kind != edgeKindImports {
			continue
		}
		if importsPerFile[edge.From] == nil {
			importsPerFile[edge.From] = map[string]struct{}{}
		}
		importsPerFile[edge.From][edge.To] = struct{}{}
	}
	for file, imports := range importsPerFile {
		result.dependsOn[file] = len(imports)
	}
	if importPath != "" {
		for _, edge := range snap.Edges {
			if edge.Kind != edgeKindImports {
				continue
			}
			if strings.HasPrefix(edge.To, importPath+"/") || edge.To == importPath {
				result.importedBy[edge.To]++
			}
		}
	}
	for _, symbol := range snap.Symbols {
		result.symbols[symbol.Location.Path]++
		if symbol.Exported && len(symbol.Signature) >= 80 {
			result.signatures[symbol.Location.Path]++
		}
	}
	return result
}

// packageImportPath reconstructs a file's Go import path from the module
// path declared in go.mod; empty when the module path is unknown.
func packageImportPathForModule(module, rel string) string {
	if module == "" {
		return ""
	}
	dir := path.Dir(rel)
	if dir == "." || dir == "/" {
		return module
	}
	return module + "/" + dir
}
