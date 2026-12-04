package impact

import (
	"go/ast"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/dotcommander/pan/internal/analyze"
	"github.com/dotcommander/pan/internal/pipeline/scan"
	"github.com/dotcommander/pan/internal/ranking"
)

func goSymbolFiles(root, target string, ranked []ranking.GoRankedFile, source *ranking.GoSource) []string {
	topLevel := make(map[string]bool)
	fields := make(map[string]bool)
	for _, rf := range ranked {
		addSymbolFileMatch(root, target, rf, topLevel, fields, source)
	}
	if len(topLevel) > 0 {
		return sortedKeys(topLevel)
	}
	return sortedKeys(fields)
}

func addSymbolFileMatch(root, target string, ranked ranking.GoRankedFile, topLevel, fields map[string]bool, source *ranking.GoSource) {
	if ranked.GoFileSymbols == nil || (ranked.Language != "" && ranked.Language != analyze.LanguageGo) {
		return
	}
	if source == nil {
		return
	}
	file, err := source.Syntax(ranked.Path)
	if err != nil {
		return
	}
	for _, declaration := range file.Decls {
		matchDeclaration(target, declaration, normalizePath(ranked.Path, root), topLevel, fields)
	}
}

func matchDeclaration(target string, declaration ast.Decl, path string, topLevel, fields map[string]bool) {
	if function, ok := declaration.(*ast.FuncDecl); ok && function.Name.Name == target {
		topLevel[path] = true
		return
	}
	declarationGroup, ok := declaration.(*ast.GenDecl)
	if !ok {
		return
	}
	for _, declared := range declarationGroup.Specs {
		matchDeclarationSpec(target, declared, path, topLevel, fields)
	}
}

func matchDeclarationSpec(target string, declared ast.Spec, path string, topLevel, fields map[string]bool) {
	switch value := declared.(type) {
	case *ast.TypeSpec:
		if value.Name.Name == target {
			topLevel[path] = true
		}
		if structType, ok := value.Type.(*ast.StructType); ok && structHasField(structType, target) {
			fields[path] = true
		}
	case *ast.ValueSpec:
		for _, name := range value.Names {
			if name.Name == target {
				topLevel[path] = true
				return
			}
		}
	}
}

func structHasField(structure *ast.StructType, target string) bool {
	for _, field := range structure.Fields.List {
		for _, name := range field.Names {
			if name.Name == target {
				return true
			}
		}
	}
	return false
}

// goImportedSymbolCommands finds root-package functions that reference a
// declaration through its imported package, then projects those functions onto
// the dispatcher command closures. It deliberately requires both package alias
// and symbol-name agreement to avoid same-name matches from unrelated imports.
func goImportedSymbolCommands(root, target string, symbolFiles []string, source *ranking.GoSource) []string {
	targetPackages := symbolPackages(symbolFiles, source)
	if len(targetPackages) == 0 {
		return nil
	}
	commands := make(map[string]bool)
	if source == nil {
		return nil
	}
	for _, path := range source.Paths() {
		if filepath.Dir(path) != "." || filepath.Ext(path) != ".go" || strings.HasSuffix(path, "_test.go") {
			continue
		}
		addImportedSymbolCommands(root, target, targetPackages, path, commands, source)
	}
	return sortedKeys(commands)
}

func symbolPackages(symbolFiles []string, source *ranking.GoSource) map[string]bool {
	packages := make(map[string]bool)
	if source == nil {
		return packages
	}
	for _, filePath := range symbolFiles {
		file, err := source.Syntax(filePath)
		if err == nil {
			packages[file.Name.Name] = true
		}
	}
	return packages
}

func addImportedSymbolCommands(root, target string, packages map[string]bool, path string, commands map[string]bool, source *ranking.GoSource) {
	file, err := source.Syntax(path)
	if err != nil || file.Name.Name != "main" {
		return
	}
	aliases := importedAliases(file, packages)
	if len(aliases) == 0 {
		return
	}
	for _, declaration := range file.Decls {
		function, ok := declaration.(*ast.FuncDecl)
		if ok && function.Recv == nil && functionReferencesTarget(function, target, aliases) {
			addReachedCommands(root, function.Name.Name, commands, source)
		}
	}
}

func importedAliases(file *ast.File, packages map[string]bool) map[string]bool {
	aliases := make(map[string]bool)
	for _, imported := range file.Imports {
		path, err := strconv.Unquote(imported.Path.Value)
		if err != nil || !packages[filepath.Base(path)] {
			continue
		}
		alias := filepath.Base(path)
		if imported.Name != nil {
			alias = imported.Name.Name
		}
		if alias != "." && alias != "_" {
			aliases[alias] = true
		}
	}
	return aliases
}

func functionReferencesTarget(function *ast.FuncDecl, target string, aliases map[string]bool) bool {
	found := false
	ast.Inspect(function, func(node ast.Node) bool {
		selector, ok := node.(*ast.SelectorExpr)
		if !ok || selector.Sel.Name != target {
			return true
		}
		owner, ok := selector.X.(*ast.Ident)
		if ok && aliases[owner.Name] {
			found = true
			return false
		}
		return true
	})
	return found
}

func addReachedCommands(root, function string, commands map[string]bool, source *ranking.GoSource) {
	reached, ok := scan.CommandsReachingFunction(root, function, source)
	if !ok {
		return
	}
	for _, command := range reached {
		commands[command] = true
	}
}
