package retrieval

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/dotcommander/pan/internal/analyze"
	"github.com/dotcommander/pan/internal/ranking"
	"golang.org/x/mod/modfile"
	"golang.org/x/mod/module"
)

func NormalizeTraceIntent(intent string) (string, error) {
	intent = strings.TrimSpace(intent)
	if !utf8.ValidString(intent) || len(intent) > 512 {
		return "", fmt.Errorf("intent must be valid UTF-8 and at most 512 bytes")
	}
	return intent, nil
}

type traceTestSource struct {
	fn         *ast.FuncDecl
	file       *ast.File
	checkCount int
	check      analyze.Location
}

type traceTestIndex struct {
	snap        analyze.Snapshot
	terms       []string
	fset        *token.FileSet
	packages    map[string]*traceTestPackages
	tests       map[analyze.Location]traceTestSource
	entries     map[token.Pos]traceKongEntry
	forwards    map[token.Pos]traceKongForward
	invocations []traceKongInvocation
}

func newTraceTestIndex(snap analyze.Snapshot, intent string) *traceTestIndex {
	return &traceTestIndex{
		snap: snap, terms: goalTerms(intent), tests: make(map[analyze.Location]traceTestSource), packages: make(map[string]*traceTestPackages),
		entries: make(map[token.Pos]traceKongEntry), forwards: make(map[token.Pos]traceKongForward),
	}
}

func (idx *traceTestIndex) recommend(entries []TraceEntry) *TraceTestRecommendation {
	recommendation := &TraceTestRecommendation{Kind: "coverage_gap", Reason: "no supported Go test in inspected source"}
	var best [4]int
	for _, entry := range entries {
		source, ok := idx.tests[entry.Symbol.Location]
		if !ok {
			continue
		}
		nameCount := idx.matchCount(ranking.SplitIdentifier(entry.Symbol.Name))
		precedence := 0
		switch entry.Kind {
		case "direct_test":
			precedence = 2
		case "linked_test":
			precedence = 1
		}
		score := [4]int{source.checkCount, nameCount, precedence, -len(entry.Path)}
		specific := source.checkCount > 0 || nameCount > 0
		// Candidate order already mirrors the existing trace for a broad fallback.
		if recommendation.Test != nil && (!specific || slices.Compare(score[:], best[:]) <= 0) {
			continue
		}
		best = score
		evidence := entry.Symbol.Location
		recommendation = &TraceTestRecommendation{Kind: "recommended", Test: &entry, Evidence: &evidence}
		switch {
		case source.checkCount > 0:
			recommendation.Evidence = &source.check
			recommendation.Reason = "intent terms match a test check"
		case nameCount > 0:
			recommendation.Reason = "intent terms match the test name"
		default:
			recommendation.Kind = "smoke_test_candidate"
			recommendation.Evidence = &entry.Path[0].Site
			recommendation.Reason = "witnessed path to the target, with no matching intent terms"
		}
		idx.testCommand(recommendation, source)
	}
	return recommendation
}

func (idx *traceTestIndex) matchCount(parts []string) int {
	count := 0
	for _, term := range idx.terms {
		if _, exact := ranking.MatchPart(parts, term); exact {
			count++
		}
	}
	return count
}

func (idx *traceTestIndex) checkEvidence(source traceTestSource, info *types.Info) (int, analyze.Location) {
	best := 0
	var evidence analyze.Location
	receivers := make(map[types.Object]bool)
	tables := make(map[types.Object]*ast.CompositeLit)
	uses := make(map[types.Object]int)
	ast.Inspect(source.fn, func(node ast.Node) bool {
		switch node := node.(type) {
		case *ast.Field:
			if traceTestingT(node.Type, source.file) {
				for _, name := range node.Names {
					if obj := info.Defs[name]; obj != nil {
						receivers[obj] = true
					}
				}
			}
		case *ast.AssignStmt:
			if node.Tok == token.DEFINE && len(node.Lhs) == 1 && len(node.Rhs) == 1 {
				name, named := node.Lhs[0].(*ast.Ident)
				table, literal := ast.Unparen(node.Rhs[0]).(*ast.CompositeLit)
				if named && literal && info.Defs[name] != nil && traceStringSlice(info.TypeOf(table)) {
					tables[info.Defs[name]] = table
				}
			}
		case *ast.Ident:
			if obj := info.Uses[node]; obj != nil {
				uses[obj]++
			}
		}
		return true
	})
	// Only the range expression may use a named table. Other references could
	// change the literal's values or let them escape before the check.
	for obj := range tables {
		if uses[obj] != 1 {
			delete(tables, obj)
		}
	}
	ast.PreorderStack(source.fn.Body, nil, func(node ast.Node, stack []ast.Node) bool {
		var site ast.Node
		var exprs []ast.Node
		switch node := node.(type) {
		case *ast.IfStmt:
			if traceFailsTest(node.Body, info, receivers) || traceFailsTest(node.Else, info, receivers) {
				site, exprs = node.Cond, []ast.Node{node.Cond}
				if node.Init != nil {
					exprs = append(exprs, node.Init)
				}
			}
		case *ast.CallExpr:
			if sel, ok := node.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name != "New" && traceAssertionPackage(info, sel.X) {
				site, exprs = node, []ast.Node{node}
			}
		}
		if site == nil {
			return true
		}
		var parts []string
		for _, expr := range exprs {
			ast.Inspect(expr, func(child ast.Node) bool {
				switch child := child.(type) {
				case *ast.Ident:
					parts = append(parts, ranking.SplitIdentifier(child.Name)...)
					parts = append(parts, traceRangeValueTerms(stack, info, child, tables)...)
				case *ast.BasicLit:
					if value, ok := traceStringLiteral(child); ok {
						parts = append(parts, goalTerms(value)...)
					}
				}
				return true
			})
		}
		if score := idx.matchCount(parts); score > best {
			best, evidence = score, traceRouteLocation(idx.fset, site.Pos())
		}
		return true
	})
	return best, evidence
}

func traceFailsTest(node ast.Node, info *types.Info, receivers map[types.Object]bool) bool {
	block, _ := node.(*ast.BlockStmt)
	if block == nil {
		return false
	}
	for _, stmt := range block.List {
		expr, ok := stmt.(*ast.ExprStmt)
		if !ok {
			continue
		}
		call, ok := expr.X.(*ast.CallExpr)
		if !ok {
			continue
		}
		method, receiver := traceKongSelector(info, call)
		if receivers[receiver] && slices.Contains([]string{"Error", "Errorf", "Fatal", "Fatalf", "Fail", "FailNow"}, method) {
			return true
		}
	}
	return false
}

func traceAssertionPackage(info *types.Info, expr ast.Expr) bool {
	ident, ok := expr.(*ast.Ident)
	if !ok {
		return false
	}
	pkg, ok := info.Uses[ident].(*types.PkgName)
	return ok && slices.Contains([]string{"github.com/stretchr/testify/assert", "github.com/stretchr/testify/require"}, pkg.Imported().Path())
}

// A string table supplies comparison values when a check uses its range variable.
func traceRangeValueTerms(stack []ast.Node, info *types.Info, ident *ast.Ident, tables map[types.Object]*ast.CompositeLit) []string {
	object := info.Uses[ident]
	if object == nil {
		return nil
	}
	for i := len(stack) - 1; i >= 0; i-- {
		loop, ok := stack[i].(*ast.RangeStmt)
		if !ok || loop.Tok != token.DEFINE {
			continue
		}
		binding, ok := loop.Value.(*ast.Ident)
		if !ok || info.Defs[binding] != object {
			continue
		}
		table, _ := ast.Unparen(loop.X).(*ast.CompositeLit)
		if name, ok := ast.Unparen(loop.X).(*ast.Ident); ok {
			table = tables[info.Uses[name]]
		}
		if table == nil || !traceStringSlice(info.TypeOf(table)) {
			return nil
		}
		var terms []string
		for _, item := range table.Elts {
			if value, ok := traceStringLiteral(item); ok {
				terms = append(terms, goalTerms(value)...)
			}
		}
		return terms
	}
	return nil
}

func traceImportName(imp *ast.ImportSpec, importPath string) string {
	if imp.Name != nil {
		return imp.Name.Name
	}
	return path.Base(importPath)
}

func traceStringLiteral(expr ast.Expr) (string, bool) {
	lit, ok := ast.Unparen(expr).(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return "", false
	}
	value, err := strconv.Unquote(lit.Value)
	return value, err == nil
}

func (idx *traceTestIndex) testCommand(rec *TraceTestRecommendation, source traceTestSource) {
	name := rec.Test.Symbol.Name
	file := rec.Test.Symbol.Location.Path
	dir := path.Dir(file)
	if !traceRunnableTest(source) || !idx.packages[dir].unambiguous() || traceDuplicateTest(source, idx.tests, dir) {
		return
	}
	for root := dir; ; root = path.Dir(root) {
		if data, ok := idx.snap.Captured[path.Join(root, "go.mod")]; ok {
			mod, err := modfile.Parse("go.mod", data, nil)
			if err != nil || mod.Module == nil || module.CheckImportPath(mod.Module.Mod.Path) != nil {
				return
			}
			pkg := "."
			if dir != root {
				pkg = "./" + strings.TrimPrefix(dir, root+"/")
			}
			expr := "^" + name + "$"
			rec.CommandArgs = []string{"go", "test", pkg, "-run", expr, "-count=1"}
			rec.WorkingDirectory = filepath.Join(idx.snap.Root, filepath.FromSlash(root))
			rec.Command = "go test " + traceShellWord(pkg) + " -run '" + expr + "' -count=1"
			return
		}
		if root == "." {
			return
		}
	}
}

type traceTestPackages struct {
	production []string
	tests      []string
}

func (idx *traceTestIndex) indexPackage(dir string, group *tracePackage) {
	packages := idx.packages[dir]
	if packages == nil {
		packages = &traceTestPackages{}
		idx.packages[dir] = packages
	}
	if len(group.production) > 0 {
		packages.production = append(packages.production, group.production[0].Name.Name)
	}
	if len(group.tests) > 0 {
		packages.tests = append(packages.tests, group.tests[0].Name.Name)
	}
}

func (p *traceTestPackages) unambiguous() bool {
	switch len(p.production) {
	case 0:
		if len(p.tests) <= 1 {
			return true
		}
		return len(p.tests) == 2 && (p.tests[0] == p.tests[1]+"_test" || p.tests[1] == p.tests[0]+"_test")
	case 1:
		for _, name := range p.tests {
			if name != p.production[0] && name != p.production[0]+"_test" {
				return false
			}
		}
		return true
	default:
		return false
	}
}

func traceDuplicateTest(source traceTestSource, tests map[analyze.Location]traceTestSource, dir string) bool {
	for loc, other := range tests {
		if other.fn != source.fn && other.fn.Name.Name == source.fn.Name.Name && path.Dir(loc.Path) == dir {
			return true
		}
	}
	return false
}

func traceRunnableTest(source traceTestSource) bool {
	fn := source.fn
	if fn.Type.TypeParams != nil || fn.Type.Results != nil || len(fn.Type.Params.List) != 1 {
		return false
	}
	param := fn.Type.Params.List[0]
	return len(param.Names) <= 1 && traceTestingT(param.Type, source.file)
}

func traceTestingT(expr ast.Expr, file *ast.File) bool {
	pointer, ok := ast.Unparen(expr).(*ast.StarExpr)
	if !ok {
		return false
	}
	sel, ok := pointer.X.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "T" {
		return false
	}
	qualifier, ok := sel.X.(*ast.Ident)
	if !ok {
		return false
	}
	for _, imp := range file.Imports {
		if name, err := strconv.Unquote(imp.Path.Value); err == nil && name == "testing" && traceImportName(imp, name) == qualifier.Name {
			return true
		}
	}
	return false
}

func traceShellWord(value string) string {
	if strings.ContainsFunc(value, func(r rune) bool {
		return r > unicode.MaxASCII || !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune("./_-", r)
	}) {
		return "'" + strings.ReplaceAll(value, "'", "'\"'\"'") + "'"
	}
	return value
}

func (idx *traceTestIndex) indexFunction(fn *ast.FuncDecl, file *ast.File, info *types.Info, locations map[token.Pos]analyze.Location) {
	location, captured := locations[fn.Name.Pos()]
	if !captured {
		return
	}
	if fn.Recv == nil && strings.HasSuffix(location.Path, "_test.go") && strings.HasPrefix(fn.Name.Name, "Test") &&
		traceIsTest(analyze.Symbol{Name: fn.Name.Name, Kind: "function", Location: location}) {
		source := traceTestSource{fn: fn, file: file}
		source.checkCount, source.check = idx.checkEvidence(source, info)
		idx.tests[location] = source
		traceInspectCalls(fn.Body, func(call *ast.CallExpr) {
			if target := traceCalledFunction(info, call.Fun); target != nil {
				var literals map[int]*ast.CompositeLit
				for i, arg := range call.Args {
					if literal, ok := ast.Unparen(arg).(*ast.CompositeLit); ok && traceStringSlice(info.TypeOf(literal)) {
						if literals == nil {
							literals = make(map[int]*ast.CompositeLit)
						}
						literals[i] = literal
					}
				}
				idx.invocations = append(idx.invocations, traceKongInvocation{location, target.Origin().Pos(), literals, traceRouteLocation(idx.fset, call.Pos())})
			}
		})
		return
	}
	idx.indexKongWiring(fn, info)
}
