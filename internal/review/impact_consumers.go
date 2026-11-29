package review

import (
	"context"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/dotcommander/pan/internal/analyze"
	"golang.org/x/mod/modfile"
)

type impactConsumerFile struct {
	path    string
	file    *ast.File
	imports map[string]string
}

// InspectImpact traces supported, explicit Go bindings in captured source.
// Parsing resolves lexical identifier objects, so a same-named local variable
// cannot inherit an interface parameter's binding. No dependency code is loaded.
func InspectImpact(ctx context.Context, snap analyze.Snapshot, change InterfaceChange) ([]ImpactSite, []string, error) {
	var limits []string
	moduleBytes, ok := snap.Captured["go.mod"]
	if !ok {
		return nil, append(limits, "captured consumer go.mod unavailable"), nil
	}
	mod, err := modfile.Parse("go.mod", moduleBytes, nil)
	if err != nil || mod.Module == nil {
		return nil, append(limits, "consumer module identity unavailable"), nil
	}
	for _, replace := range mod.Replace {
		if replace.Old.Path == change.Module {
			if replace.New.Version == "" && change.ProviderRoot != "" {
				target := replace.New.Path
				if !filepath.IsAbs(target) {
					target = filepath.Join(snap.Root, target)
				}
				if filepath.Clean(target) == filepath.Clean(change.ProviderRoot) {
					continue
				}
			}
			return nil, append(limits, "provider module replacement requires explicit provider identity verification"), nil
		}
	}
	for name := range snap.Captured {
		if name != "go.mod" && path.Base(name) == "go.mod" {
			return nil, append(limits, "nested consumer modules are unsupported"), nil
		}
	}
	fset := token.NewFileSet()
	var files []impactConsumerFile
	var names []string
	for name := range snap.Captured {
		if strings.HasSuffix(name, ".go") {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		data := snap.Captured[name]
		if impactConditionalFilename(name) {
			limits = append(limits, "platform-selected file omitted: "+name)
			continue
		}
		file, parseErr := parser.ParseFile(fset, name, data, parser.ParseComments)
		if parseErr != nil {
			limits = append(limits, "could not parse "+name)
			continue
		}
		if impactHasBuildConstraint(file) {
			limits = append(limits, "conditional build file omitted: "+name)
			continue
		}
		imports := map[string]string{}
		for _, imp := range file.Imports {
			value, e := strconv.Unquote(imp.Path.Value)
			if e != nil {
				continue
			}
			alias := path.Base(value)
			if imp.Name != nil {
				alias = imp.Name.Name
			}
			imports[alias] = value
			if value == change.Package && (alias == "." || alias == "_") {
				limits = append(limits, "unsupported provider import binding in "+name)
			}
		}
		files = append(files, impactConsumerFile{name, file, imports})
	}
	var sites []ImpactSite
	// Function identities include directory, package and declaration object.
	impacted := map[string]map[string]analyze.Location{}
	for _, source := range files {
		for _, decl := range source.file.Decls {
			if err := ctx.Err(); err != nil {
				return nil, nil, err
			}
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			if fn.Type.TypeParams != nil {
				limits = append(limits, "generic function binding requires inspection in "+source.path)
				continue
			}
			ast.Inspect(fn.Body, func(node ast.Node) bool {
				call, ok := node.(*ast.CallExpr)
				if !ok {
					return true
				}
				selector, ok := call.Fun.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				method := impactChangedMethod(change, selector.Sel.Name)
				if method == nil {
					return true
				}
				receiver, ok := selector.X.(*ast.Ident)
				if !ok || receiver.Obj == nil {
					for _, imported := range source.imports {
						if imported == change.Package {
							limits = append(limits, "unresolved receiver for changed method spelling in "+source.path)
							break
						}
					}
					return true
				}
				typ, binding := impactExplicitObjectType(receiver.Obj)
				if !impactInterfaceType(typ, source.imports, change) {
					if typ == nil {
						for _, imported := range source.imports {
							if imported == change.Package {
								limits = append(limits, "inferred receiver requires inspection in "+source.path)
								break
							}
						}
					}
					return true
				}
				disposition, reason := "reference", "typed receiver binds to changed interface"
				if method.Kind == "removed" {
					disposition, reason = "incompatible", "call selects a removed interface member"
				} else if method.After != nil && call.Ellipsis == token.NoPos && !impactAcceptsArity(method.After, len(call.Args)) {
					disposition, reason = "incompatible", "argument count cannot satisfy the changed method"
				} else if call.Ellipsis != token.NoPos {
					limits = append(limits, "expanded call arguments require inspection in "+source.path)
				}
				if len(call.Args) == 1 {
					if _, expansion := call.Args[0].(*ast.CallExpr); expansion && method.Kind != "removed" {
						disposition, reason = "reference", "argument expression may supply multiple values and requires inspection"
					}
				}
				kind := "caller"
				if strings.HasSuffix(source.path, "_test.go") {
					kind = "test"
				}
				sites = append(sites, ImpactSite{Method: method.Name, Kind: kind, Disposition: disposition, Location: impactSourceLocation(fset, call.Pos()), Binding: impactSourceLocation(fset, binding), Reason: reason})
				if fn.Recv == nil && kind == "caller" {
					key := path.Dir(source.path) + "/" + source.file.Name.Name + "/" + fn.Name.Name
					if impacted[key] == nil {
						impacted[key] = map[string]analyze.Location{}
					}
					impacted[key][method.Name] = impactSourceLocation(fset, fn.Pos())
				}
				return true
			})
		}
	}
	// Only explicit assertions establish implementation evidence in this slice.
	for _, source := range files {
		for _, decl := range source.file.Decls {
			group, ok := decl.(*ast.GenDecl)
			if !ok || group.Tok != token.VAR {
				continue
			}
			for _, spec := range group.Specs {
				value, ok := spec.(*ast.ValueSpec)
				if !ok || len(value.Names) != 1 || value.Names[0].Name != "_" || len(value.Values) != 1 || !impactInterfaceType(value.Type, source.imports, change) {
					continue
				}
				concrete := impactAssertionType(value.Values[0])
				if concrete == "" {
					limits = append(limits, "unsupported conformance assertion in "+source.path)
					continue
				}
				for _, method := range change.Methods {
					location := impactSourceLocation(fset, value.Pos())
					disposition, reason := "inspect", "explicit conformance assertion requires inspection after interface change"
					if method.Kind == "removed" {
						disposition, reason = "reference", "removing an interface member does not invalidate concrete conformance"
					}
					var found []*ast.FuncDecl
					for _, candidate := range files {
						if path.Dir(candidate.path) != path.Dir(source.path) || candidate.file.Name.Name != source.file.Name.Name {
							continue
						}
						for _, d := range candidate.file.Decls {
							m, yes := d.(*ast.FuncDecl)
							if yes && m.Recv != nil && len(m.Recv.List) == 1 && impactReceiverName(m.Recv.List[0].Type) == concrete && m.Name.Name == method.Name {
								found = append(found, m)
							}
						}
					}
					if len(found) == 1 {
						m := found[0]
						location = impactSourceLocation(fset, m.Pos())
						arity, variadic := impactFuncArity(m.Type)
						if method.After != nil && (arity != method.After.Arity || variadic != method.After.Variadic) {
							disposition, reason = "incompatible", "asserted concrete implementation has a different method parameter shape"
						}
					} else {
						limits = append(limits, fmt.Sprintf("concrete method resolution incomplete for %s.%s in %s", concrete, method.Name, source.path))
					}
					sites = append(sites, ImpactSite{Method: method.Name, Kind: "implementation", Disposition: disposition, Location: location, Binding: impactSourceLocation(fset, value.Pos()), Reason: reason})
				}
			}
		}
	}
	for _, source := range files {
		if !strings.HasSuffix(source.path, "_test.go") {
			continue
		}
		for _, decl := range source.file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			ast.Inspect(fn.Body, func(node ast.Node) bool {
				call, ok := node.(*ast.CallExpr)
				if !ok {
					return true
				}
				id, ok := call.Fun.(*ast.Ident)
				if !ok {
					return true
				}
				// A resolved identifier must refer to a top-level function, never a local alias.
				if id.Obj != nil {
					if target, ok := id.Obj.Decl.(*ast.FuncDecl); !ok || target.Recv != nil {
						return true
					}
				}
				key := path.Dir(source.path) + "/" + source.file.Name.Name + "/" + id.Name
				for method, binding := range impacted[key] {
					sites = append(sites, ImpactSite{Method: method, Kind: "test", Disposition: "linked", Location: impactSourceLocation(fset, call.Pos()), Binding: binding, Reason: "same-package test calls a function with a supported interface use"})
				}
				return true
			})
		}
	}
	sort.Slice(sites, func(i, j int) bool {
		a, b := sites[i], sites[j]
		if a.Method != b.Method {
			return a.Method < b.Method
		}
		if a.Location.Path != b.Location.Path {
			return a.Location.Path < b.Location.Path
		}
		if a.Location.Line != b.Location.Line {
			return a.Location.Line < b.Location.Line
		}
		return a.Kind < b.Kind
	})
	sort.Strings(limits)
	return sites, slices.Compact(limits), ctx.Err()
}

func impactChangedMethod(change InterfaceChange, name string) *MethodChange {
	for i := range change.Methods {
		if change.Methods[i].Name == name {
			return &change.Methods[i]
		}
	}
	return nil
}
func impactExplicitObjectType(object *ast.Object) (ast.Expr, token.Pos) {
	switch d := object.Decl.(type) {
	case *ast.Field:
		return d.Type, d.Pos()
	case *ast.ValueSpec:
		return d.Type, d.Pos()
	}
	return nil, token.NoPos
}
func impactInterfaceType(expr ast.Expr, imports map[string]string, change InterfaceChange) bool {
	selector, ok := expr.(*ast.SelectorExpr)
	if !ok || selector.Sel.Name != change.Interface {
		return false
	}
	qualifier, ok := selector.X.(*ast.Ident)
	return ok && qualifier.Obj == nil && imports[qualifier.Name] == change.Package
}
func impactSourceLocation(fset *token.FileSet, pos token.Pos) analyze.Location {
	p := fset.Position(pos)
	return analyze.Location{Path: p.Filename, Line: p.Line, Column: p.Column}
}
func impactAcceptsArity(method *MethodDeclaration, n int) bool {
	if method.Variadic {
		return n >= method.Arity-1
	}
	return n == method.Arity
}
func impactReceiverName(expr ast.Expr) string {
	if p, ok := expr.(*ast.StarExpr); ok {
		expr = p.X
	}
	if id, ok := expr.(*ast.Ident); ok {
		return id.Name
	}
	return ""
}
func impactAssertionType(expr ast.Expr) string {
	if composite, ok := expr.(*ast.CompositeLit); ok {
		return impactReceiverName(composite.Type)
	}
	if address, ok := expr.(*ast.UnaryExpr); ok && address.Op == token.AND {
		if composite, ok := address.X.(*ast.CompositeLit); ok {
			return impactReceiverName(composite.Type)
		}
	}
	call, ok := expr.(*ast.CallExpr)
	if !ok || len(call.Args) != 1 {
		return ""
	}
	id, ok := call.Args[0].(*ast.Ident)
	if !ok || id.Name != "nil" {
		return ""
	}
	typ := call.Fun
	if parens, ok := typ.(*ast.ParenExpr); ok {
		typ = parens.X
	}
	return impactReceiverName(typ)
}
func impactFuncArity(fn *ast.FuncType) (int, bool) {
	count := 0
	variadic := false
	if fn.Params == nil {
		return count, variadic
	}
	for _, field := range fn.Params.List {
		n := len(field.Names)
		if n == 0 {
			n = 1
		}
		count += n
		if _, ok := field.Type.(*ast.Ellipsis); ok {
			variadic = true
		}
	}
	return count, variadic
}

func impactHasBuildConstraint(file *ast.File) bool {
	for _, group := range file.Comments {
		for _, comment := range group.List {
			if strings.HasPrefix(comment.Text, "//go:build") || strings.HasPrefix(comment.Text, "// +build") {
				return true
			}
		}
	}
	return false
}

func impactConditionalFilename(name string) bool {
	stem := strings.TrimSuffix(path.Base(name), ".go")
	stem = strings.TrimSuffix(stem, "_test")
	parts := strings.Split(stem, "_")
	if len(parts) < 2 {
		return false
	}
	platforms := " android darwin dragonfly freebsd illumos ios js linux netbsd openbsd plan9 solaris wasip1 windows aix 386 amd64 amd64p32 arm arm64 loong64 mips mipsle mips64 mips64le ppc64 ppc64le riscv64 s390x sparc64 wasm "
	return strings.Contains(platforms, " "+parts[len(parts)-1]+" ")
}
