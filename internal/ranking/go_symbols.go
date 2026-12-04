package ranking

import (
	"bytes"
	"go/ast"
	"go/printer"
	"go/token"
	"strings"
)

// importPathFor joins the module path with a slash dir. Root dirs and empty
// modules yield the plain module / empty string.
func importPathFor(module, dir string) string {
	switch {
	case module == "":
		return ""
	case dir == "." || dir == "":
		return module
	default:
		return module + "/" + dir
	}
}

func funcGoSymbol(fset *token.FileSet, fn *ast.FuncDecl) GoSymbol {
	sym := GoSymbol{
		Name:        fn.Name.Name,
		Kind:        "function",
		Signature:   signature(fset, fn.Type),
		Exported:    fn.Name.IsExported(),
		Line:        fset.Position(fn.Pos()).Line,
		EndLine:     fset.Position(fn.End()).Line,
		ParamCount:  countFields(fn.Type.Params),
		ResultCount: countFields(fn.Type.Results),
		Doc:         firstSentence(fn.Doc),
	}
	if fn.Recv != nil && len(fn.Recv.List) > 0 {
		sym.Kind = "method"
		sym.Receiver = typeString(fset, fn.Recv.List[0].Type)
	}
	return sym
}

func genGoSymbols(fset *token.FileSet, decl *ast.GenDecl) []GoSymbol {
	var out []GoSymbol
	for _, spec := range decl.Specs {
		switch s := spec.(type) {
		case *ast.TypeSpec:
			kind := "type"
			switch s.Type.(type) {
			case *ast.StructType:
				kind = "struct"
			case *ast.InterfaceType:
				kind = "interface"
			}
			out = append(out, GoSymbol{
				Name:     s.Name.Name,
				Kind:     kind,
				Exported: s.Name.IsExported(),
				Line:     fset.Position(s.Pos()).Line,
				EndLine:  fset.Position(s.End()).Line,
				Doc:      firstSentence(decl.Doc),
			})
		case *ast.ValueSpec:
			kind := "variable"
			if decl.Tok.String() == "const" {
				kind = "constant"
			}
			for _, name := range s.Names {
				out = append(out, GoSymbol{
					Name:     name.Name,
					Kind:     kind,
					Exported: name.IsExported(),
					Line:     fset.Position(s.Pos()).Line,
					EndLine:  fset.Position(s.End()).Line,
					Doc:      firstSentence(decl.Doc),
				})
			}
		}
	}
	return out
}

// countFields counts AST fields, not names: "a, b int" is one field. This
// matches the ParamCount convention used by the pipeline consumers, which
// treat it as an arity signal rather than an exact parameter count.
func countFields(fields *ast.FieldList) int {
	if fields == nil {
		return 0
	}
	return fields.NumFields()
}

// signature renders "(name, name) type, type" from a function type. Parameter
// names are preferred over types; unnamed parameters fall back to types.
func signature(fset *token.FileSet, typ *ast.FuncType) string {
	var params []string
	if typ.Params != nil {
		for _, field := range typ.Params.List {
			if len(field.Names) > 0 {
				for _, name := range field.Names {
					params = append(params, name.Name)
				}
			} else {
				params = append(params, typeString(fset, field.Type))
			}
		}
	}
	var results []string
	if typ.Results != nil {
		for _, field := range typ.Results.List {
			results = append(results, typeString(fset, field.Type))
		}
	}
	out := "(" + strings.Join(params, ", ") + ")"
	if len(results) > 0 {
		if len(results) == 1 {
			out += " " + results[0]
		} else {
			out += " (" + strings.Join(results, ", ") + ")"
		}
	}
	return out
}

// typeString renders an expression's source text through the printer so it
// matches how the file was parsed, independent of original formatting.
func typeString(fset *token.FileSet, expr ast.Expr) string {
	if expr == nil {
		return ""
	}
	var buf bytes.Buffer
	if err := printer.Fprint(&buf, fset, expr); err != nil {
		return ""
	}
	return buf.String()
}

// firstSentence returns the doc comment text up to the first sentence break.
func firstSentence(doc *ast.CommentGroup) string {
	if doc == nil {
		return ""
	}
	text := strings.TrimSpace(doc.Text())
	if text == "" {
		return ""
	}
	if idx := strings.IndexAny(text, ".\n"); idx >= 0 {
		return strings.TrimSpace(text[:idx+1])
	}
	return text
}
