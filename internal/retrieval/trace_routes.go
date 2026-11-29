package retrieval

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"path"
	"sort"
	"strconv"
	"strings"

	"github.com/dotcommander/pan/internal/analyze"
)

type traceRouteFile struct {
	name    string
	file    *ast.File
	imports map[string]string
}

// TraceRoutes resolves literal net/http registrations from captured syntax.
// Registrations with a known pattern survive even when their handler is unresolved.
func TraceRoutes(ctx context.Context, snap analyze.Snapshot) ([]TraceRoute, []TraceGap, error) {
	fset := token.NewFileSet()
	var files []traceRouteFile
	var gaps []TraceGap
	var names []string
	for name := range snap.Captured {
		if strings.HasSuffix(name, ".go") && !strings.HasSuffix(name, "_test.go") {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		file, err := parser.ParseFile(fset, name, snap.Captured[name], parser.ParseComments)
		if err != nil {
			gaps = append(gaps, TraceGap{Root: snap.Root, Site: analyze.Location{Path: name}, Reason: "route source could not be parsed"})
			continue
		}
		if traceRouteConditional(name, file) {
			gaps = append(gaps, TraceGap{Root: snap.Root, Site: analyze.Location{Path: name}, Reason: "conditional Go route source requires build selection"})
			continue
		}
		imports := map[string]string{}
		for _, imp := range file.Imports {
			value, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				continue
			}
			alias := path.Base(value)
			if imp.Name != nil {
				alias = imp.Name.Name
			}
			imports[alias] = value
		}
		files = append(files, traceRouteFile{name, file, imports})
	}
	var routes []TraceRoute
	for _, source := range files {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		ast.Inspect(source.file, func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok {
				return true
			}
			selector, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || (selector.Sel.Name != "HandleFunc" && selector.Sel.Name != "Handle") {
				return true
			}
			receiver, ok := selector.X.(*ast.Ident)
			if !ok {
				return true
			}
			if !traceHTTPQualifier(receiver, source.imports) && !traceServeMux(receiver, source.imports) {
				return true
			}
			site := traceRouteLocation(fset, call.Pos())
			gap := func(reason string) { gaps = append(gaps, TraceGap{Root: snap.Root, Site: site, Reason: reason}) }
			if len(call.Args) != 2 {
				gap("net/http registration arguments unresolved")
				return true
			}
			literal, ok := call.Args[0].(*ast.BasicLit)
			if !ok || literal.Kind != token.STRING {
				gap("net/http pattern is dynamic")
				return true
			}
			pattern, err := strconv.Unquote(literal.Value)
			if err != nil {
				return true
			}
			parts := strings.Split(pattern, " ")
			if len(parts) != 2 || !traceHTTPMethod(parts[0]) || !strings.HasPrefix(parts[1], "/") || strings.ContainsAny(parts[1], "{}?#\t\n") {
				gap("net/http pattern requires a supported explicit method and literal path")
				return true
			}
			route := TraceRoute{Method: parts[0], Path: parts[1], Site: site}
			if selector.Sel.Name == "HandleFunc" {
				if handler, ok := call.Args[1].(*ast.Ident); ok {
					var matches []analyze.Location
					for _, candidate := range files {
						if path.Dir(candidate.name) != path.Dir(source.name) || candidate.file.Name.Name != source.file.Name.Name {
							continue
						}
						for _, declaration := range candidate.file.Decls {
							fn, ok := declaration.(*ast.FuncDecl)
							if ok && fn.Recv == nil && fn.Name.Name == handler.Name && (handler.Obj == nil || handler.Obj.Decl == fn) {
								location := traceRouteLocation(fset, fn.Pos())
								location.Column = 0 // Go snapshot declarations are line-based.
								matches = append(matches, location)
							}
						}
					}
					if len(matches) == 1 {
						route.Handler = &matches[0]
						route.HandlerID = path.Dir(source.name) + ":" + source.file.Name.Name + ":" + handler.Name
					}
				}
			}
			if route.Handler == nil {
				gap("registration handler declaration is unresolved or ambiguous")
			}
			routes = append(routes, route)
			return true
		})
	}
	return routes, gaps, ctx.Err()
}

func traceRouteLocation(fset *token.FileSet, position token.Pos) analyze.Location {
	p := fset.PositionFor(position, false)
	return analyze.Location{Path: p.Filename, Line: p.Line, Column: p.Column}
}

func traceHTTPQualifier(id *ast.Ident, imports map[string]string) bool {
	return id.Obj == nil && imports[id.Name] == "net/http"
}

func traceServeMux(id *ast.Ident, imports map[string]string) bool {
	if id.Obj == nil {
		return false
	}
	var typ ast.Expr
	var initial ast.Expr
	switch declaration := id.Obj.Decl.(type) {
	case *ast.Field:
		typ = declaration.Type
	case *ast.ValueSpec:
		typ = declaration.Type
		if len(declaration.Names) == 1 && len(declaration.Values) == 1 {
			initial = declaration.Values[0]
		}
	case *ast.AssignStmt:
		if len(declaration.Lhs) == 1 && len(declaration.Rhs) == 1 {
			initial = declaration.Rhs[0]
		}
	}
	if pointer, ok := typ.(*ast.StarExpr); ok {
		if selector, ok := pointer.X.(*ast.SelectorExpr); ok && selector.Sel.Name == "ServeMux" {
			if qualifier, ok := selector.X.(*ast.Ident); ok && traceHTTPQualifier(qualifier, imports) {
				return true
			}
		}
	}
	call, ok := initial.(*ast.CallExpr)
	if !ok || len(call.Args) != 0 {
		return false
	}
	selector, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || selector.Sel.Name != "NewServeMux" {
		return false
	}
	qualifier, ok := selector.X.(*ast.Ident)
	return ok && traceHTTPQualifier(qualifier, imports)
}

func traceHTTPMethod(method string) bool {
	switch method {
	case "GET", "HEAD", "POST", "PUT", "DELETE", "PATCH", "OPTIONS", "CONNECT", "TRACE":
		return true
	}
	return false
}

func traceRouteConditional(name string, file *ast.File) bool {
	for _, group := range file.Comments {
		for _, comment := range group.List {
			if strings.HasPrefix(comment.Text, "//go:build") || strings.HasPrefix(comment.Text, "// +build") {
				return true
			}
		}
	}
	stem := strings.TrimSuffix(strings.TrimSuffix(path.Base(name), ".go"), "_test")
	parts := strings.Split(stem, "_")
	if len(parts) < 2 {
		return false
	}
	platforms := " aix android darwin dragonfly freebsd hurd illumos ios js linux nacl netbsd openbsd plan9 solaris wasip1 windows zos 386 amd64 amd64p32 arm arm64 loong64 mips mipsle mips64 mips64le ppc ppc64 ppc64le riscv riscv64 s390 s390x sparc sparc64 wasm "
	return strings.Contains(platforms, " "+parts[len(parts)-1]+" ")
}
