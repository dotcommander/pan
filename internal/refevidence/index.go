// Package refevidence indexes captured text and syntax for request-scoped
// reference consumers. Its projections retain each consumer's counting rules.
package refevidence

import (
	"context"
	"fmt"
	"go/ast"
	"go/token"
	"strings"
	"unicode"

	"github.com/dotcommander/pan/internal/analyze"
)

// Counts separates production and test-file evidence.
type Counts struct{ Source, Tests int }

// Index keeps independent lexical and syntactic projections of admitted files.
type Index struct {
	snapshot     analyze.Snapshot
	ascii        map[string]Counts
	unicode      map[string]map[string]struct{}
	identifiers  map[string]Counts
	declarations map[string]Counts
	goFiles      int
}

// New builds the Unicode word-membership projection for admitted files.
func New(ctx context.Context, snap analyze.Snapshot) (*Index, error) {
	index, err := newIndex(ctx, snap, false)
	if err != nil {
		return nil, err
	}
	index.unicode = map[string]map[string]struct{}{}
	for _, file := range snap.Files {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		data, _ := snap.Source(file.Path)
		words := map[string]struct{}{}
		for _, word := range strings.FieldsFunc(string(data), func(r rune) bool { return r != '_' && !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
			words[word] = struct{}{}
		}
		index.unicode[file.Path] = words
	}
	return index, nil
}

// NewGo builds only ASCII word multiplicities across admitted Go files.
func NewGo(ctx context.Context, snap analyze.Snapshot) (*Index, error) {
	index, err := newIndex(ctx, snap, true)
	if err != nil {
		return nil, err
	}
	index.ascii = map[string]Counts{}
	for _, file := range index.snapshot.Files {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		data, _ := snap.Source(file.Path)
		test := strings.HasSuffix(file.Path, "_test.go")
		for _, word := range strings.FieldsFunc(string(data), func(r rune) bool { return !asciiWord(r) }) {
			add(index.ascii, word, test)
		}
	}
	return index, nil
}

// NewGoSyntax validates admitted Go capture without tokenizing source text.
// IndexGo lazily builds the AST identifier and declaration projections.
func NewGoSyntax(ctx context.Context, snap analyze.Snapshot) (*Index, error) {
	return newIndex(ctx, snap, true)
}

func newIndex(ctx context.Context, snap analyze.Snapshot, goOnly bool) (*Index, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	index := &Index{snapshot: snap}
	index.snapshot.Files = make([]analyze.File, 0, len(snap.Files))
	for _, file := range snap.Files {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if goOnly && file.Language != analyze.LanguageGo {
			continue
		}
		if _, ok := snap.Captured[file.Path]; !ok {
			return nil, fmt.Errorf("captured source unavailable for reference evidence: %s", file.Path)
		}
		index.snapshot.Files = append(index.snapshot.Files, file)
		if file.Language == analyze.LanguageGo {
			index.goFiles++
		}
	}
	return index, nil
}

// HasGoFiles includes captured empty Go files.
func (i *Index) HasGoFiles() bool { return i.goFiles > 0 }

// ASCII counts ASCII word multiplicities across admitted Go files.
func (i *Index) ASCII(name string) Counts { return i.ascii[name] }

// UnicodeWords returns per-file Unicode word membership. Treat it as read-only.
func (i *Index) UnicodeWords(path string) map[string]struct{} { return i.unicode[path] }

// IndexGo adds identifier occurrences and every top-level declaration count.
// The analyzer owns the syntax capture and any required captured-byte parse.
func (i *Index) IndexGo(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if i.identifiers != nil {
		return nil
	}
	if err := i.snapshot.EnsureGoSyntax(ctx); err != nil {
		return err
	}
	identifiers := map[string]Counts{}
	declarations := map[string]Counts{}
	for _, file := range i.snapshot.Files {
		if file.Language != analyze.LanguageGo {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := i.snapshot.GoSyntax.Errors[file.Path]; err != nil {
			return fmt.Errorf("reference syntax %s: %w", file.Path, err)
		}
		parsed := i.snapshot.GoSyntax.Files[file.Path]
		if parsed == nil {
			return fmt.Errorf("reference syntax unavailable: %s", file.Path)
		}
		test := strings.HasSuffix(file.Path, "_test.go")
		ast.Inspect(parsed, func(node ast.Node) bool {
			if ident, ok := node.(*ast.Ident); ok && ident.Name != "_" && ident.Name != "." {
				add(identifiers, ident.Name, test)
			}
			return true
		})
		for _, decl := range parsed.Decls {
			for _, name := range DeclaredNames(decl) {
				add(declarations, name, test)
			}
		}
	}
	i.identifiers = identifiers
	i.declarations = declarations
	return nil
}

// AST returns identifier occurrences and all top-level declaration counts.
func (i *Index) AST(name string) (Counts, Counts) { return i.identifiers[name], i.declarations[name] }

func add(counts map[string]Counts, name string, test bool) {
	value := counts[name]
	if test {
		value.Tests++
	} else {
		value.Source++
	}
	counts[name] = value
}

func asciiWord(r rune) bool {
	return r == '_' || r >= '0' && r <= '9' || r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z'
}

// DeclaredNames includes methods and excludes interface methods and fields.
func DeclaredNames(decl ast.Decl) []string {
	switch d := decl.(type) {
	case *ast.FuncDecl:
		return []string{d.Name.Name}
	case *ast.GenDecl:
		if d.Tok == token.IMPORT {
			return nil
		}
		var names []string
		for _, spec := range d.Specs {
			switch s := spec.(type) {
			case *ast.TypeSpec:
				names = append(names, s.Name.Name)
			case *ast.ValueSpec:
				for _, ident := range s.Names {
					names = append(names, ident.Name)
				}
			}
		}
		return names
	}
	return nil
}
