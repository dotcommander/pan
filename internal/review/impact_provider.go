package review

import (
	"bytes"
	"context"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/dotcommander/pan/internal/analyze"
	"golang.org/x/mod/modfile"
)

const impactBlobLimit = 1 << 20

// CompareInterface compares a locally resolved Git declaration with captured source.
func CompareInterface(ctx context.Context, snap analyze.Snapshot, base, selector string) (InterfaceChange, error) {
	var result InterfaceChange
	dot := strings.LastIndex(selector, ".")
	if dot < 0 || dot == len(selector)-1 {
		return result, fmt.Errorf("interface selector must name a relative package directory and exported type")
	}
	dir, name := path.Clean(selector[:dot]), selector[dot+1:]
	if path.IsAbs(dir) || dir == ".." || strings.HasPrefix(dir, "../") || strings.Contains(dir, ":") || !token.IsExported(name) || !token.IsIdentifier(name) {
		return result, fmt.Errorf("invalid interface selector %q", selector)
	}
	root, err := filepath.EvalSymlinks(snap.Root)
	if err != nil {
		return result, err
	}
	gitRoot, err := impactGit(ctx, root, 4096, "rev-parse", "--show-toplevel")
	if err != nil {
		return result, err
	}
	resolvedRoot, err := filepath.EvalSymlinks(strings.TrimSpace(string(gitRoot)))
	if err != nil || resolvedRoot != root {
		return result, fmt.Errorf("provider root must equal its Git worktree root")
	}
	commit, err := impactGit(ctx, root, 128, "rev-parse", "--verify", "--end-of-options", base+"^{commit}")
	if err != nil {
		return result, fmt.Errorf("resolve local base: %w", err)
	}
	result.Base = strings.TrimSpace(string(commit))
	currentModule, err := impactModule(snap.Captured["go.mod"])
	if err != nil {
		return result, fmt.Errorf("captured provider go.mod: %w", err)
	}
	baseSources, err := impactBaseSources(ctx, root, result.Base, dir)
	if err != nil {
		return result, err
	}
	baseModule, err := impactModule(baseSources["go.mod"])
	if err != nil {
		return result, fmt.Errorf("base provider go.mod: %w", err)
	}
	if currentModule != baseModule {
		return result, fmt.Errorf("provider module identity changed from %s to %s", baseModule, currentModule)
	}
	result.Module, result.Package, result.Interface = currentModule, currentModule, name
	if dir != "." {
		result.Package += "/" + dir
	}
	before, beforeLimits, foundBefore, err := impactInterface(baseSources, dir, name, result.Package)
	if err != nil {
		return result, fmt.Errorf("base interface: %w", err)
	}
	after, afterLimits, foundAfter, err := impactInterface(snap.Captured, dir, name, result.Package)
	if err != nil {
		return result, fmt.Errorf("captured interface: %w", err)
	}
	if !foundBefore && !foundAfter {
		return result, fmt.Errorf("interface %q absent from inspected declarations", selector)
	}
	result.Limits = append(beforeLimits, afterLimits...)
	// A skipped signature could otherwise look like a removal on the other side.
	if len(result.Limits) > 0 {
		return result, nil
	}
	if (!foundAfter && !snap.Status.Complete) || impactProviderScopeSkipped(snap.Status, dir) {
		result.Limits = append(result.Limits, "provider package has omitted source; method comparison unresolved")
		return result, nil
	}
	names := make(map[string]bool)
	for n := range before {
		names[n] = true
	}
	for n := range after {
		names[n] = true
	}
	ordered := make([]string, 0, len(names))
	for n := range names {
		ordered = append(ordered, n)
	}
	sort.Strings(ordered)
	result.Methods = make([]MethodChange, 0)
	for _, n := range ordered {
		b, a := before[n], after[n]
		if b != nil && a != nil && b.Signature == a.Signature {
			continue
		}
		kind := "signature_changed"
		if b == nil {
			kind = "added"
		}
		if a == nil {
			kind = "removed"
		}
		result.Methods = append(result.Methods, MethodChange{Name: n, Kind: kind, Before: b, After: a})
	}
	return result, nil
}

func impactProviderScopeSkipped(status analyze.Status, dir string) bool {
	if len(status.Limits) != 0 {
		return true
	}
	for _, skip := range status.Skipped {
		name, _, ok := strings.Cut(skip, " (")
		if !ok || strings.HasPrefix(skip, "... (") {
			return true
		}
		if name == dir || strings.HasPrefix(dir, name+"/") ||
			(path.Dir(name) == dir && strings.HasSuffix(name, ".go") && !strings.HasSuffix(name, "_test.go")) {
			return true
		}
	}
	return false
}

func impactModule(data []byte) (string, error) {
	if len(data) == 0 {
		return "", fmt.Errorf("module source unavailable")
	}
	f, err := modfile.Parse("go.mod", data, nil)
	if err != nil {
		return "", err
	}
	if f.Module == nil {
		return "", fmt.Errorf("module declaration unavailable")
	}
	return f.Module.Mod.Path, nil
}

// impactGit bounds stdout while retaining context cancellation and local-only reads.
func impactGit(ctx context.Context, root string, limit int64, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"--no-optional-locks", "-C", root}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_NO_LAZY_FETCH=1", "GIT_TERMINAL_PROMPT=0", "GIT_NO_REPLACE_OBJECTS=1")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	data, readErr := io.ReadAll(io.LimitReader(stdout, limit+1))
	if readErr != nil || int64(len(data)) > limit {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return nil, fmt.Errorf("Git read exceeded bounded output or failed")
	}
	if err := cmd.Wait(); err != nil {
		return nil, fmt.Errorf("local Git %s failed: %w", args[0], err)
	}
	return data, nil
}

func impactBaseSources(ctx context.Context, root, commit, dir string) (map[string][]byte, error) {
	listing, err := impactGit(ctx, root, 2<<20, "ls-tree", "-r", "-z", commit, "--", "go.mod", dir)
	if err != nil {
		return nil, err
	}
	entries := bytes.Split(listing, []byte{0})
	if len(entries) > 10001 {
		return nil, fmt.Errorf("base tree exceeds 10000 entries")
	}
	result := make(map[string][]byte)
	total := 0
	for _, entry := range entries {
		if len(entry) == 0 {
			continue
		}
		parts := bytes.SplitN(entry, []byte{'\t'}, 2)
		if len(parts) != 2 {
			return nil, fmt.Errorf("invalid Git tree entry")
		}
		name := string(parts[1])
		if name != "go.mod" && (path.Dir(name) != dir || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go")) {
			continue
		}
		fields := strings.Fields(string(parts[0]))
		if len(fields) != 3 || fields[1] != "blob" || (fields[0] != "100644" && fields[0] != "100755") {
			return nil, fmt.Errorf("base source %s is not a regular blob", name)
		}
		data, err := impactGit(ctx, root, impactBlobLimit, "cat-file", "blob", fields[2])
		if err != nil {
			return nil, err
		}
		total += len(data)
		if total > 8<<20 {
			return nil, fmt.Errorf("base sources exceed 8 MiB")
		}
		result[name] = data
	}
	return result, nil
}

func impactInterface(sources map[string][]byte, dir, name, pkg string) (map[string]*MethodDeclaration, []string, bool, error) {
	methods := make(map[string]*MethodDeclaration)
	var limits []string
	found := false
	paths := make([]string, 0, len(sources))
	for p := range sources {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, p := range paths {
		if path.Dir(p) != dir || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			continue
		}
		fs := token.NewFileSet()
		f, err := parser.ParseFile(fs, p, sources[p], parser.ParseComments)
		if err != nil {
			return nil, nil, false, err
		}
		imports := make(map[string]string)
		for _, imp := range f.Imports {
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
		for _, decl := range f.Decls {
			gen, ok := decl.(*ast.GenDecl)
			if !ok {
				continue
			}
			for _, spec := range gen.Specs {
				t, ok := spec.(*ast.TypeSpec)
				if !ok || t.Name.Name != name {
					continue
				}
				if found {
					return nil, nil, false, fmt.Errorf("ambiguous interface declaration %s", name)
				}
				found = true
				if impactConditionalFilename(p) || impactHasBuildConstraint(f) {
					limits = append(limits, "conditional provider declaration requires build selection")
					continue
				}
				it, ok := t.Type.(*ast.InterfaceType)
				if !ok {
					return nil, nil, false, fmt.Errorf("%s is not a direct interface", name)
				}
				if t.TypeParams != nil {
					limits = append(limits, "generic interface comparison unsupported")
					continue
				}
				for _, field := range it.Methods.List {
					if len(field.Names) != 1 {
						limits = append(limits, "embedded interface comparison unsupported")
						continue
					}
					fn, ok := field.Type.(*ast.FuncType)
					if !ok {
						limits = append(limits, "unsupported interface member")
						continue
					}
					sig, ok := impactFunctionSignature(fn, imports, pkg)
					if !ok {
						limits = append(limits, "unsupported signature for "+field.Names[0].Name)
						continue
					}
					arity := 0
					variadic := false
					if fn.Params != nil {
						for _, parameter := range fn.Params.List {
							n := len(parameter.Names)
							if n == 0 {
								n = 1
							}
							arity += n
							_, variadic = parameter.Type.(*ast.Ellipsis)
						}
					}
					position := fs.Position(field.Pos())
					methods[field.Names[0].Name] = &MethodDeclaration{Location: analyze.Location{Path: p, Line: position.Line, Column: position.Column}, Signature: sig, Arity: arity, Variadic: variadic}
				}
			}
		}
	}
	return methods, limits, found, nil
}

func impactFunctionSignature(fn *ast.FuncType, imports map[string]string, pkg string) (string, bool) {
	parameters, ok := impactFieldTypes(fn.Params, imports, pkg)
	if !ok {
		return "", false
	}
	results, ok := impactFieldTypes(fn.Results, imports, pkg)
	return "func(" + parameters + ")(" + results + ")", ok
}

func impactFieldTypes(fields *ast.FieldList, imports map[string]string, pkg string) (string, bool) {
	var types []string
	if fields != nil {
		for _, field := range fields.List {
			typ, ok := impactType(field.Type, imports, pkg)
			if !ok {
				return "", false
			}
			n := len(field.Names)
			if n == 0 {
				n = 1
			}
			for i := 0; i < n; i++ {
				types = append(types, typ)
			}
		}
	}
	return strings.Join(types, ","), true
}

func impactType(expr ast.Expr, imports map[string]string, pkg string) (string, bool) {
	switch t := expr.(type) {
	case *ast.Ident:
		if t.Obj == nil {
			switch t.Name {
			case "byte":
				return "uint8", true
			case "rune":
				return "int32", true
			}
		}
		if t.Obj == nil && strings.Contains(" bool string byte rune int int8 int16 int32 int64 uint uint8 uint16 uint32 uint64 uintptr float32 float64 complex64 complex128 error any ", " "+t.Name+" ") {
			return t.Name, true
		}
		return pkg + "." + t.Name, true
	case *ast.SelectorExpr:
		id, ok := t.X.(*ast.Ident)
		if !ok || imports[id.Name] == "" {
			return "", false
		}
		return imports[id.Name] + "." + t.Sel.Name, true
	case *ast.StarExpr:
		x, ok := impactType(t.X, imports, pkg)
		return "*" + x, ok
	case *ast.Ellipsis:
		x, ok := impactType(t.Elt, imports, pkg)
		return "..." + x, ok
	case *ast.ArrayType:
		x, ok := impactType(t.Elt, imports, pkg)
		if t.Len == nil {
			return "[]" + x, ok
		}
		literal, valid := t.Len.(*ast.BasicLit)
		if !valid {
			return "", false
		}
		return "[" + literal.Value + "]" + x, ok
	case *ast.MapType:
		k, a := impactType(t.Key, imports, pkg)
		v, b := impactType(t.Value, imports, pkg)
		return "map[" + k + "]" + v, a && b
	case *ast.FuncType:
		return impactFunctionSignature(t, imports, pkg)
	case *ast.ParenExpr:
		return impactType(t.X, imports, pkg)
	case *ast.InterfaceType:
		if len(t.Methods.List) == 0 {
			return "any", true
		}
	}
	return "", false
}
