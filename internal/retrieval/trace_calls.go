package retrieval

import (
	"context"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"maps"
	"path"
	"slices"
	"sort"
	"strings"
	"unicode"

	"github.com/dotcommander/pan/internal/analyze"
	"github.com/dotcommander/pan/internal/ranking"
	"github.com/dotcommander/pan/internal/repo"
)

const traceCallDepth = 3
const traceDeclarationLimit = 1000
const traceReadLimit = 10

// TraceCalls returns witnessed incoming call paths over captured declarations.
// A local type pass adds test calls without loading modules or dependency code.
func TraceCalls(ctx context.Context, snap analyze.Snapshot, ranked []ranking.RankedFile, selector, intent string) (TraceReport, error) {
	out := TraceReport{Callers: []TraceEntry{}, Tests: []TraceEntry{}, Paths: make(map[analyze.Location][]TraceHop)}
	query := ParseFindQuery(selector)
	matches := Find(ranked, query.Name, query.Kind, query.File)
	matches = slices.DeleteFunc(matches, func(m SymbolMatch) bool {
		return (!strings.HasPrefix(query.Name, "symbol:") && m.Basis != BasisExact) ||
			(m.Symbol.Kind != "function" && m.Symbol.Kind != "method") ||
			analyze.LanguageForPath(m.Symbol.Location.Path) != analyze.LanguageGo
	})
	if len(matches) == 0 {
		return out, fmt.Errorf("no matching Go function in captured scope for %q", selector)
	}
	if len(matches) > 1 {
		var candidates []string
		for _, match := range matches[:min(5, len(matches))] {
			candidates = append(candidates, match.Handle)
		}
		return out, fmt.Errorf("ambiguous function %q; select a handle: %s", selector, strings.Join(candidates, ", "))
	}
	out.Target = matches[0].Symbol
	out.TargetRoot = snap.Root
	out.Bounds = TraceBounds{CallHops: traceCallDepth, Declarations: traceDeclarationLimit, Callers: traceReadLimit, Tests: traceReadLimit,
		ServicePaths: traceServiceLimit, UnresolvedJoins: traceServiceLimit}
	if analyze.LanguageForPath(out.Target.Location.Path) != analyze.LanguageGo {
		return out, fmt.Errorf("review trace currently requires a captured Go function")
	}
	var recommendation *traceTestIndex
	if intent != "" {
		recommendation = newTraceTestIndex(snap, intent)
	}
	edges, localGaps, err := traceCapturedCalls(ctx, snap, recommendation)
	if err != nil {
		return out, err
	}
	out.Gaps = append(out.Gaps, localGaps...)
	// Captured type evidence wins at the same expression. Conflicting targets
	// remain unresolved rather than producing competing resolved paths.
	bySite := make(map[analyze.Location]analyze.Edge)
	conflicts := make(map[analyze.Location]bool)
	for _, edge := range append(edges, snap.Edges...) {
		if edge.Kind != "calls" || edge.Target == nil {
			continue
		}
		if old, ok := bySite[edge.Location]; ok && *old.Target != *edge.Target {
			conflicts[edge.Location] = true
		}
		bySite[edge.Location] = edge
	}
	incoming := make(map[analyze.Location][]analyze.Edge)
	for site, edge := range bySite {
		if conflicts[site] {
			out.Gaps = append(out.Gaps, TraceGap{Root: snap.Root, Site: site, Reason: "conflicting call target evidence"})
			continue
		}
		incoming[*edge.Target] = append(incoming[*edge.Target], edge)
	}
	for key := range incoming {
		sort.Slice(incoming[key], func(i, j int) bool { return traceLocationLess(incoming[key][i].Location, incoming[key][j].Location) })
	}
	symbols := make(map[analyze.Location]analyze.Symbol)
	byFile := make(map[string][]analyze.Symbol)
	for _, symbol := range snap.Symbols {
		if analyze.LanguageForPath(symbol.Location.Path) == analyze.LanguageGo && (symbol.Kind == "function" || symbol.Kind == "method") {
			symbols[symbol.Location] = symbol
			byFile[symbol.Location.Path] = append(byFile[symbol.Location.Path], symbol)
		}
	}
	out.Paths[out.Target.Location] = []TraceHop{}
	queue := []analyze.Location{out.Target.Location}
	frontierCut := false
	for len(queue) > 0 {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		current := queue[0]
		queue = queue[1:]
		witness := out.Paths[current]
		if len(witness) >= traceCallDepth {
			for _, edge := range incoming[current] {
				if caller, ok := traceCaller(byFile[edge.Location.Path], edge); ok {
					if _, seen := out.Paths[caller.Location]; !seen {
						frontierCut = true
					}
				}
			}
			continue
		}
		for _, edge := range incoming[current] {
			callee, ok := symbols[current]
			if !ok || !edge.CallsSymbol(callee) {
				continue
			}
			caller, ok := traceCaller(byFile[edge.Location.Path], edge)
			if !ok {
				out.Gaps = append(out.Gaps, TraceGap{Root: snap.Root, Site: edge.Location, Reason: "enclosing caller declaration unresolved"})
				continue
			}
			if _, seen := out.Paths[caller.Location]; seen {
				continue
			}
			if len(out.Paths) >= traceDeclarationLimit {
				frontierCut = true
				continue
			}
			hops := []TraceHop{{Root: snap.Root, Kind: "calls", Confidence: edge.Confidence, Site: edge.Location, Destination: current}}
			hops = append(hops, witness...)
			out.Paths[caller.Location] = hops
			queue = append(queue, caller.Location)
			entry := TraceEntry{Root: snap.Root, Symbol: caller, Kind: "caller", Path: hops}
			if traceIsTest(caller) {
				entry.Kind = "linked_test"
				if len(hops) == 1 {
					entry.Kind = "direct_test"
				}
				out.Tests = append(out.Tests, entry)
			} else if !strings.HasSuffix(caller.Location.Path, "_test.go") {
				out.Callers = append(out.Callers, entry)
			}
		}
	}
	names := make(map[string]bool)
	for location := range out.Paths {
		names[symbols[location].Name] = true
	}
	for _, edge := range snap.Edges {
		if edge.Kind == "calls" && edge.Target == nil && names[edge.To] {
			if _, resolved := bySite[edge.Location]; !resolved {
				out.Gaps = append(out.Gaps, TraceGap{Root: snap.Root, Site: edge.Location, Reason: "call spelling matches a traced declaration but target is unresolved"})
			}
		}
	}
	less := func(a, b TraceEntry) int {
		if len(a.Path) != len(b.Path) {
			return len(a.Path) - len(b.Path)
		}
		if traceLocationLess(a.Symbol.Location, b.Symbol.Location) {
			return -1
		}
		if traceLocationLess(b.Symbol.Location, a.Symbol.Location) {
			return 1
		}
		return 0
	}
	slices.SortFunc(out.Callers, less)
	slices.SortFunc(out.Tests, less)
	if recommendation != nil {
		candidates := append(slices.Clone(out.Tests), recommendation.dispatchTests(ctx, &out, symbols)...)
		slices.SortStableFunc(candidates, less)
		out.TestRecommendation = recommendation.recommend(candidates)
	}
	for _, section := range []struct {
		name    string
		entries *[]TraceEntry
	}{{"callers", &out.Callers}, {"tests", &out.Tests}} {
		if len(*section.entries) > traceReadLimit {
			out.Truncations = append(out.Truncations, analyze.Truncation{Field: section.name, Shown: traceReadLimit, Total: len(*section.entries), Reason: "read list bound"})
			*section.entries = (*section.entries)[:traceReadLimit]
		}
	}
	if frontierCut {
		out.FrontierCut = true
		out.Gaps = append(out.Gaps, TraceGap{Root: snap.Root, Reason: "incoming traversal frontier cut; omitted count unknown"})
	}
	if !snap.Status.Complete || slices.ContainsFunc(snap.Status.Skipped, func(skip string) bool { return skip != ".git (excluded)" }) {
		out.Gaps = append(out.Gaps, TraceGap{Root: snap.Root, Reason: "capture limits and exclusions constrain caller and test coverage; inspect analysis status"})
	}
	slices.SortFunc(out.Gaps, func(a, b TraceGap) int {
		if traceLocationLess(a.Site, b.Site) {
			return -1
		}
		if traceLocationLess(b.Site, a.Site) {
			return 1
		}
		return strings.Compare(a.Reason, b.Reason)
	})
	out.Gaps = slices.Compact(out.Gaps)
	return out, ctx.Err()
}

func traceLocationLess(a, b analyze.Location) bool {
	if a.Path != b.Path {
		return a.Path < b.Path
	}
	if a.Line != b.Line {
		return a.Line < b.Line
	}
	return a.Column < b.Column
}

func traceCaller(symbols []analyze.Symbol, edge analyze.Edge) (analyze.Symbol, bool) {
	var found analyze.Symbol
	count := 0
	for _, symbol := range symbols {
		if (symbol.Kind == "function" || symbol.Kind == "method") && symbol.Name == edge.From && symbol.Location.Path == edge.Location.Path && symbol.Location.Line <= edge.Location.Line && symbol.EndLine >= edge.Location.Line {
			found = symbol
			count++
		}
	}
	return found, count == 1
}

func traceIsTest(symbol analyze.Symbol) bool {
	if !strings.HasSuffix(symbol.Location.Path, "_test.go") {
		return false
	}
	if symbol.Kind != "function" {
		return false
	}
	for _, prefix := range []string{"Test", "Benchmark", "Example", "Fuzz"} {
		suffix, ok := strings.CutPrefix(symbol.Name, prefix)
		if ok && (suffix == "" || !unicode.IsLower([]rune(suffix)[0])) {
			return true
		}
	}
	return false
}

type tracePackage struct {
	production []*ast.File
	tests      []*ast.File
}

type traceImporter struct {
	ctx      context.Context
	fset     *token.FileSet
	files    map[string][]*ast.File
	checking map[string]bool
	packages map[string]*types.Package
}

func (i *traceImporter) Import(name string) (*types.Package, error) {
	if err := i.ctx.Err(); err != nil {
		return nil, err
	}
	if pkg := i.packages[name]; pkg != nil {
		return pkg, nil
	}
	files := i.files[name]
	if len(files) == 0 || i.checking[name] {
		return nil, fmt.Errorf("import %q is outside captured module evidence or cyclic", name)
	}
	i.checking[name] = true
	pkg, _ := i.config().Check(name, i.fset, files, nil)
	delete(i.checking, name)
	if pkg == nil {
		return nil, fmt.Errorf("cannot check captured import %q", name)
	}
	i.packages[name] = pkg
	return pkg, nil
}

func (i *traceImporter) config() *types.Config {
	return &types.Config{Importer: i, Error: func(error) {}, DisableUnusedImportCheck: true}
}

func traceCapturedCalls(ctx context.Context, snap analyze.Snapshot, recommendation *traceTestIndex) ([]analyze.Edge, []TraceGap, error) {
	fset := token.NewFileSet()
	groups := map[string]*tracePackage{}
	groupDirs := map[string]string{}
	packageNames := map[string]int{}
	moduleRoots := map[string]string{}
	var gaps []TraceGap
	var names []string
	for name, data := range snap.Captured {
		switch {
		case strings.HasSuffix(name, ".go"):
			names = append(names, name)
		case path.Base(name) == "go.mod":
			moduleRoots[path.Dir(name)] = repo.ModulePathBytes(data)
		}
	}
	slices.Sort(names)
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		file, err := parser.ParseFile(fset, name, snap.Captured[name], parser.ParseComments|parser.SkipObjectResolution)
		if err != nil {
			gaps = append(gaps, TraceGap{Root: snap.Root, Site: analyze.Location{Path: name}, Reason: "captured Go parse failed"})
			continue
		}
		if traceRouteConditional(name, file) {
			gaps = append(gaps, TraceGap{Root: snap.Root, Site: analyze.Location{Path: name}, Reason: "local type evidence omits conditional Go source"})
			continue
		}
		dir := path.Dir(name)
		key := dir + ":" + file.Name.Name
		if groups[key] == nil {
			groups[key] = &tracePackage{}
			groupDirs[key] = dir
		}
		group := groups[key]
		if strings.HasSuffix(name, "_test.go") {
			group.tests = append(group.tests, file)
		} else {
			if len(group.production) == 0 {
				packageNames[dir]++
			}
			group.production = append(group.production, file)
		}
	}
	imports := make(map[string][]*ast.File)
	ambiguous := make(map[string]bool)
	for key, group := range groups {
		dir := groupDirs[key]
		name := traceImportPath(dir, moduleRoots)
		if len(group.production) == 0 || name == "" {
			continue
		}
		if packageNames[dir] != 1 || imports[name] != nil {
			ambiguous[name] = true
		}
		imports[name] = group.production
	}
	for name := range ambiguous {
		delete(imports, name)
	}
	importer := &traceImporter{ctx: ctx, fset: fset, files: imports, checking: map[string]bool{}, packages: map[string]*types.Package{}}

	type declKey struct {
		location analyze.Location
		name     string
	}
	decls := make(map[declKey]analyze.Location)
	duplicate := make(map[declKey]bool)
	for _, symbol := range snap.Symbols {
		if symbol.Kind != "function" && symbol.Kind != "method" {
			continue
		}
		key := declKey{symbol.Location, symbol.Name}
		if _, exists := decls[key]; exists {
			duplicate[key] = true
		}
		decls[key] = symbol.Location
	}
	locations := map[token.Pos]analyze.Location{}
	for _, group := range groups {
		for _, file := range append(slices.Clone(group.production), group.tests...) {
			for _, declaration := range file.Decls {
				fn, ok := declaration.(*ast.FuncDecl)
				if !ok {
					continue
				}
				pos := fset.PositionFor(fn.Pos(), false)
				key := declKey{analyze.Location{Path: pos.Filename, Line: pos.Line}, fn.Name.Name}
				if loc, exists := decls[key]; exists && !duplicate[key] {
					locations[fn.Name.Pos()] = loc
				}
			}
		}
	}
	if recommendation != nil {
		recommendation.fset = fset
	}
	var edges []analyze.Edge
	for _, key := range slices.Sorted(maps.Keys(groups)) {
		group := groups[key]
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		files := append(slices.Clone(group.production), group.tests...)
		info := &types.Info{Uses: map[*ast.Ident]types.Object{}, Selections: map[*ast.SelectorExpr]*types.Selection{}}
		if recommendation != nil {
			recommendation.indexPackage(groupDirs[key], group)
			info.Defs = make(map[*ast.Ident]types.Object)
			info.Types = make(map[ast.Expr]types.TypeAndValue)
		}
		config := importer.config()
		_, _ = config.Check(key, fset, files, info)
		for _, file := range files {
			for _, declaration := range file.Decls {
				fn, ok := declaration.(*ast.FuncDecl)
				if !ok || fn.Body == nil {
					continue
				}
				if recommendation != nil {
					recommendation.indexFunction(fn, file, info, locations)
				}
				ast.Inspect(fn.Body, func(node ast.Node) bool {
					call, ok := node.(*ast.CallExpr)
					if !ok {
						return true
					}
					target := traceCalledFunction(info, call.Fun)
					if target == nil {
						return true
					}
					destination, ok := locations[target.Origin().Pos()]
					if !ok {
						return true
					}
					site := fset.PositionFor(call.Pos(), false)
					edges = append(edges, analyze.Edge{Kind: "calls", From: fn.Name.Name, To: target.Name(), Confidence: analyze.ConfidenceConfirmed,
						Location: analyze.Location{Path: site.Filename, Line: site.Line, Column: site.Column}, Target: &destination})
					return true
				})
			}
		}
	}
	return edges, gaps, ctx.Err()
}

func traceImportPath(dir string, roots map[string]string) string {
	for root := dir; ; root = path.Dir(root) {
		if module, exists := roots[root]; exists {
			if root == dir || module == "" {
				return module
			}
			if root == "." {
				return path.Join(module, dir)
			}
			return path.Join(module, strings.TrimPrefix(dir, root+"/"))
		}
		if root == "." {
			return ""
		}
	}
}

func traceCalledFunction(info *types.Info, expr ast.Expr) *types.Func {
	var obj types.Object
	switch callee := ast.Unparen(expr).(type) {
	case *ast.Ident:
		obj = info.Uses[callee]
	case *ast.SelectorExpr:
		obj = info.Uses[callee.Sel]
	case *ast.IndexExpr:
		return traceCalledFunction(info, callee.X)
	case *ast.IndexListExpr:
		return traceCalledFunction(info, callee.X)
	}
	fn, _ := obj.(*types.Func)
	return fn
}
