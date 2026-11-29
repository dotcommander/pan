package retrieval

import (
	"context"
	"go/ast"
	"go/token"
	"go/types"
	"path"
	"reflect"
	"slices"
	"strings"
	"unicode"

	"github.com/dotcommander/pan/internal/analyze"
)

const traceKongPackage = "github.com/alecthomas/kong"

type traceKongEntry struct {
	arg         int
	root        types.Type
	declaration analyze.Location
	parse       analyze.Location
}

type traceKongForward struct {
	arg      int
	entryArg int
	entry    token.Pos
	site     analyze.Location
}

type traceKongInvocation struct {
	test     analyze.Location
	callee   token.Pos
	literals map[int]*ast.CompositeLit
	site     analyze.Location
}

func traceInspectCalls(body *ast.BlockStmt, visit func(*ast.CallExpr)) {
	ast.Inspect(body, func(node ast.Node) bool {
		switch node := node.(type) {
		case *ast.FuncLit:
			return false
		case *ast.CallExpr:
			if node.Ellipsis == token.NoPos {
				visit(node)
			}
		}
		return true
	})
}

func (idx *traceTestIndex) indexKongWiring(fn *ast.FuncDecl, info *types.Info) {
	uses := make(map[types.Object]int)
	firstUse := make(map[types.Object]token.Pos)
	reassigned := make(map[types.Object]bool)
	ast.Inspect(fn.Body, func(node ast.Node) bool {
		if ident, ok := node.(*ast.Ident); ok && info.Uses[ident] != nil {
			object := info.Uses[ident]
			uses[object]++
			if firstUse[object] == token.NoPos {
				firstUse[object] = ident.Pos()
			}
		}
		if stmt, ok := node.(*ast.AssignStmt); ok {
			for _, lhs := range stmt.Lhs {
				if name, ok := lhs.(*ast.Ident); ok && info.Uses[name] != nil {
					reassigned[info.Uses[name]] = true
				}
			}
		}
		return true
	})
	// Match kong.New and Parse assignments in the entry's body. Their operands
	// must be the same source objects when passed to Parse and Context.Run.
	// A later use of args (for diagnostics, for example) does not change what
	// was passed at its first use.
	constructors := make(map[types.Object]types.Type)
	type parsed struct {
		entry  traceKongEntry
		parser types.Object
	}
	contexts := make(map[types.Object]parsed)
	for _, stmt := range fn.Body.List {
		binding, call := traceKongAssignment(stmt, info)
		if call == nil {
			continue
		}
		sel, recv := traceKongSelector(info, call)
		if sel == "" {
			continue
		}
		switch sel {
		case "New":
			pkg, ok := recv.(*types.PkgName)
			if ok && pkg.Imported().Path() == traceKongPackage && len(call.Args) > 0 && traceStaticKongOptions(info, call.Args[1:], pkg) {
				if root, ok := types.Unalias(info.TypeOf(call.Args[0])).(*types.Pointer); ok {
					constructors[binding] = root
				}
			}
		case "Parse":
			if root := constructors[recv]; root != nil && len(call.Args) == 1 {
				if arg := traceForwardedArgument(fn, info, firstUse, call.Args[0]); arg >= 0 {
					contexts[binding] = parsed{traceKongEntry{arg, root, traceRouteLocation(idx.fset, fn.Pos()), traceRouteLocation(idx.fset, call.Pos())}, recv}
				}
			}
		}
	}

	var entry traceKongEntry
	entryCount := 0
	var forward traceKongForward
	forwardCount := 0
	// kctx.Run may occur in several branches and alongside context bindings.
	// A parser passed elsewhere or a reassigned context is ambiguous.
	runs := make(map[types.Object]bool)
	traceInspectCalls(fn.Body, func(call *ast.CallExpr) {
		if sel, recv := traceKongSelector(info, call); sel == "Run" && contexts[recv].parser != nil {
			runs[recv] = true
		}
		callee := traceCalledFunction(info, call.Fun)
		if callee == nil {
			return
		}
		for argIndex, arg := range call.Args {
			if param := traceForwardedArgument(fn, info, firstUse, arg); param >= 0 {
				forwardCount++
				forward = traceKongForward{param, argIndex, callee.Origin().Pos(), traceRouteLocation(idx.fset, call.Pos())}
			}
		}
	})
	for receiver := range runs {
		parsed := contexts[receiver]
		if !reassigned[receiver] && uses[parsed.parser] == 1 {
			entryCount++
			entry = parsed.entry
		}
	}
	if entryCount == 1 && len(contexts) == 1 {
		idx.entries[fn.Name.Pos()] = entry
	}
	if forwardCount == 1 {
		idx.forwards[fn.Name.Pos()] = forward
	}
}

func traceKongAssignment(stmt ast.Stmt, info *types.Info) (types.Object, *ast.CallExpr) {
	assign, ok := stmt.(*ast.AssignStmt)
	if !ok || assign.Tok != token.DEFINE || len(assign.Lhs) == 0 || len(assign.Rhs) != 1 {
		return nil, nil
	}
	ident, ok := assign.Lhs[0].(*ast.Ident)
	if !ok || ident.Name == "_" || info.Defs[ident] == nil {
		return nil, nil
	}
	call, _ := ast.Unparen(assign.Rhs[0]).(*ast.CallExpr)
	return info.Defs[ident], call
}

func traceKongSelector(info *types.Info, call *ast.CallExpr) (string, types.Object) {
	sel, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if !ok {
		return "", nil
	}
	ident, ok := ast.Unparen(sel.X).(*ast.Ident)
	if !ok {
		return "", nil
	}
	return sel.Sel.Name, info.Uses[ident]
}

func traceStaticKongOptions(info *types.Info, args []ast.Expr, pkg *types.PkgName) bool {
	for _, arg := range args {
		switch arg := ast.Unparen(arg).(type) {
		case *ast.CallExpr:
			name, recv := traceKongSelector(info, arg)
			if recv != pkg || !slices.Contains([]string{"Name", "Description", "UsageOnError", "Help", "Writers", "Exit", "Bind", "BindTo"}, name) {
				return false
			}
		case *ast.CompositeLit:
			sel, ok := arg.Type.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != "Vars" {
				return false
			}
			ident, ok := sel.X.(*ast.Ident)
			if !ok || info.Uses[ident] != pkg {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func traceForwardedArgument(fn *ast.FuncDecl, info *types.Info, firstUse map[types.Object]token.Pos, expr ast.Expr) int {
	ident, ok := ast.Unparen(expr).(*ast.Ident)
	if !ok {
		return -1
	}
	obj := info.Uses[ident]
	if obj == nil || firstUse[obj] != ident.Pos() || !traceStringSlice(obj.Type()) {
		return -1
	}
	index := 0
	for _, param := range fn.Type.Params.List {
		for _, name := range param.Names {
			if info.Defs[name] == obj {
				return index
			}
			index++
		}
		if len(param.Names) == 0 {
			index++
		}
	}
	return -1
}

func traceStringSlice(t types.Type) bool {
	if t == nil {
		return false
	}
	slice, ok := types.Unalias(t).(*types.Slice)
	return ok && types.Identical(slice.Elem(), types.Typ[types.String])
}

func (idx *traceTestIndex) dispatchTests(ctx context.Context, report *TraceReport, symbols map[analyze.Location]analyze.Symbol) []TraceEntry {
	type methodKey struct{ dir, pkg, receiver string }
	methodIdentity := func(symbol analyze.Symbol) methodKey {
		receiver, _, _ := strings.Cut(strings.TrimPrefix(symbol.Receiver, "*"), "[")
		return methodKey{path.Dir(symbol.Location.Path), symbol.Package, receiver}
	}
	runs := make(map[methodKey]int)
	for _, symbol := range symbols {
		if symbol.Kind == "method" && symbol.Name == "Run" {
			runs[methodIdentity(symbol)]++
		}
	}
	var entries []TraceEntry
	best := make(map[analyze.Location]TraceEntry)
	for _, invocation := range idx.invocations {
		if ctx.Err() != nil {
			break
		}
		entry, direct := idx.entries[invocation.callee]
		arg := entry.arg
		var forward *traceKongForward
		if !direct {
			helper, ok := idx.forwards[invocation.callee]
			if !ok {
				continue
			}
			entry, ok = idx.entries[helper.entry]
			if !ok || helper.entryArg != entry.arg {
				continue
			}
			arg, forward = helper.arg, &helper
		}
		route := traceKongRoute(invocation.literals[arg], entry.root)
		if route == token.NoPos {
			report.Gaps = append(report.Gaps, TraceGap{Root: idx.snap.Root, Site: invocation.site, Reason: "Kong test dispatch route is computed or unresolved"})
			continue
		}
		pos := idx.fset.PositionFor(route, false)
		destination := analyze.Location{Path: pos.Filename, Line: pos.Line}
		if method, ok := symbols[destination]; !ok || runs[methodIdentity(method)] != 1 {
			report.Gaps = append(report.Gaps, TraceGap{Root: idx.snap.Root, Site: invocation.site, Reason: "Kong Run declaration is ambiguous or not captured"})
			continue
		}
		downstream, ok := report.Paths[destination]
		if !ok {
			report.Gaps = append(report.Gaps, TraceGap{Root: idx.snap.Root, Site: invocation.site, Reason: "Kong command has no witnessed path to the target within trace bounds"})
			continue
		}
		site := invocation.site
		var hops []TraceHop
		if forward != nil {
			helperPos := idx.fset.PositionFor(invocation.callee, false)
			hops = append(hops, TraceHop{Root: idx.snap.Root, Kind: "calls", Confidence: analyze.ConfidenceConfirmed, Site: site,
				Destination: analyze.Location{Path: helperPos.Filename, Line: helperPos.Line}})
			site = forward.site
		}
		// The literal invocation witnesses arrival at the entry, whose captured
		// Parse/Run wiring supplies the conditional hop to the command method.
		hops = append(hops, TraceHop{Root: idx.snap.Root, Kind: "calls", Confidence: analyze.ConfidenceConfirmed, Site: site, Destination: entry.declaration})
		hops = append(hops, TraceHop{Root: idx.snap.Root, Kind: "kong_dispatch", Confidence: "candidate", Site: entry.parse, Destination: destination})
		hops = append(hops, downstream...)
		if len(hops) > traceCallDepth {
			report.FrontierCut = true
			report.Gaps = append(report.Gaps, TraceGap{Root: idx.snap.Root, Site: invocation.site, Reason: "Kong dispatch path exceeds trace call depth"})
			continue
		}
		if previous, ok := best[invocation.test]; !ok || len(hops) < len(previous.Path) {
			best[invocation.test] = TraceEntry{Root: idx.snap.Root, Kind: "cli_dispatch_test", Symbol: symbols[invocation.test], Path: hops}
		}
	}
	for _, entry := range best {
		entries = append(entries, entry)
	}
	return entries
}

type traceKongModel struct {
	commands    map[string]types.Type
	flags       map[string]bool
	positionals int
	required    int
	variadic    bool
}

func traceKongRoute(literal *ast.CompositeLit, root types.Type) token.Pos {
	if literal == nil || slices.ContainsFunc(literal.Elts, func(expr ast.Expr) bool {
		_, keyed := expr.(*ast.KeyValueExpr)
		return keyed
	}) {
		return token.NoPos
	}
	node := root
	model, ok := traceKongFields(node)
	if !ok {
		return token.NoPos
	}
	flags := model.flags
	matched, positional := false, false
	positionals := 0
	for i := 0; i < len(literal.Elts); i++ {
		word, ok := traceStringLiteral(literal.Elts[i])
		if !ok {
			return token.NoPos
		}
		if word == "--" && !positional {
			if !matched || len(model.commands) != 0 {
				return token.NoPos
			}
			positional = true
			continue
		}
		if strings.HasPrefix(word, "-") && !positional {
			flag, _, inline := strings.Cut(word, "=")
			takesValue, known := flags[flag]
			if !known || (!takesValue && inline) {
				return token.NoPos
			}
			if takesValue && !inline {
				i++
				if i >= len(literal.Elts) {
					return token.NoPos
				}
				if value, literal := traceStringLiteral(literal.Elts[i]); literal && strings.HasPrefix(value, "-") {
					return token.NoPos
				}
			}
			continue
		}
		if len(model.commands) == 0 && matched {
			positionals++
			continue
		}
		child, ok := model.commands[word]
		if !ok {
			return token.NoPos
		}
		node, matched = child, true
		model, ok = traceKongFields(node)
		if !ok {
			return token.NoPos
		}
		for name, takesValue := range model.flags {
			if _, conflict := flags[name]; conflict {
				return token.NoPos
			}
			flags[name] = takesValue
		}
	}
	if !matched || len(model.commands) > 0 || positionals < model.required || (!model.variadic && positionals > model.positionals) {
		return token.NoPos
	}
	named, ok := traceKongNamed(node)
	if !ok {
		return token.NoPos
	}
	for i := 0; i < named.NumMethods(); i++ {
		if method := named.Method(i); method.Name() == "Run" {
			return method.Pos()
		}
	}
	return token.NoPos
}

func traceKongNamed(t types.Type) (*types.Named, bool) {
	t = types.Unalias(t)
	if pointer, ok := t.(*types.Pointer); ok {
		t = types.Unalias(pointer.Elem())
	}
	named, ok := t.(*types.Named)
	return named, ok
}

func traceKongFields(t types.Type) (traceKongModel, bool) {
	named, ok := traceKongNamed(t)
	if !ok {
		return traceKongModel{}, false
	}
	fields, ok := named.Underlying().(*types.Struct)
	if !ok {
		return traceKongModel{}, false
	}
	model := traceKongModel{commands: make(map[string]types.Type), flags: make(map[string]bool)}
	for i := 0; i < fields.NumFields(); i++ {
		field, tag := fields.Field(i), reflect.StructTag(fields.Tag(i))
		if !field.Exported() {
			continue
		}
		if tag.Get("kong") == "-" {
			continue
		}
		_, embeds := tag.Lookup("embed")
		if field.Embedded() || embeds || tag.Get("kong") != "" || tag.Get("prefix") != "" ||
			tag.Get("aliases") != "" || strings.Contains(tag.Get("default"), "withargs") {
			return traceKongModel{}, false
		}
		name := tag.Get("name")
		if name == "" {
			name = traceKongName(field.Name())
		}
		if strings.Contains(name, "$") {
			return traceKongModel{}, false
		}
		if _, cmd := tag.Lookup("cmd"); cmd {
			if _, exists := model.commands[name]; exists {
				return traceKongModel{}, false
			}
			model.commands[name] = field.Type()
			continue
		}
		if _, arg := tag.Lookup("arg"); arg {
			if model.variadic {
				return traceKongModel{}, false
			}
			model.positionals++
			_, optional := tag.Lookup("optional")
			_, defaulted := tag.Lookup("default")
			if !optional && !defaulted {
				model.required++
			}
			_, model.variadic = field.Type().Underlying().(*types.Slice)
			continue
		}
		flagType := field.Type()
		if pointer, ok := flagType.(*types.Pointer); ok {
			flagType = pointer.Elem()
		}
		basic, ok := types.Unalias(flagType).(*types.Basic)
		if !ok || basic.Kind() == types.Invalid || tag.Get("type") == "counter" {
			continue
		}
		takesValue := basic.Kind() != types.Bool
		for _, flag := range []string{"--" + name, "-" + tag.Get("short")} {
			if flag == "-" {
				continue
			}
			if _, exists := model.flags[flag]; exists {
				return traceKongModel{}, false
			}
			model.flags[flag] = takesValue
		}
	}
	return model, model.positionals == 0 || len(model.commands) == 0
}

// Kong's default namer separates character classes and keeps an acronym's
// final capital with the lowercase word that follows it.
func traceKongName(name string) string {
	class := func(r rune) int {
		switch {
		case unicode.IsUpper(r):
			return 1
		case unicode.IsLower(r):
			return 2
		case unicode.IsDigit(r):
			return 3
		default:
			return 4
		}
	}
	var out strings.Builder
	runes := []rune(name)
	for i, r := range runes {
		if i > 0 {
			prev, cur := class(runes[i-1]), class(r)
			startsWord := prev == 1 && cur == 1 && i+1 < len(runes) && class(runes[i+1]) == 2
			if startsWord || (prev != cur && !(prev == 1 && cur == 2)) {
				out.WriteByte('-')
			}
		}
		out.WriteRune(unicode.ToLower(r))
	}
	return out.String()
}
