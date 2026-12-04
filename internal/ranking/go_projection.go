// Package ranking provides projections over captured repository evidence.
package ranking

import (
	"context"
	"fmt"
	"go/ast"
	"go/token"
	"math"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/dotcommander/pan/internal/analyze"
	"github.com/dotcommander/pan/internal/config"
	"github.com/dotcommander/pan/internal/repo"
)

// GoConfig controls index construction. MaxFileSize <= 0 applies the default
// cap; a negative value disables the cap. MaxTokens is accepted for call-site
// compatibility and ignored: the index is never token-budgeted.
type GoConfig struct {
	MaxTokens   int
	MaxFileSize int
}

// GoSymbol is one declared symbol in a file.
type GoSymbol struct {
	Name        string // e.g. "Agent", "New", "Run"
	Kind        string // "function", "method", "struct", "interface", "constant", "variable", "type"
	Signature   string // e.g. "(ctx, provider, opts) *Agent" — params + return, no func keyword
	Receiver    string // e.g. "*Agent" — methods only, empty for functions
	Exported    bool   // true if the symbol name is exported
	Line        int    // 1-based source line number (0 = unknown)
	EndLine     int    // 1-based end line number (0 = unknown, same as Line when unavailable)
	ParamCount  int    // parameter count (funcs/methods); 0 otherwise
	ResultCount int    // return value count (funcs/methods); 0 otherwise
	Doc         string // first sentence of the doc comment (empty if none)
}

// LineSpan returns the symbol's source span in lines. Files whose parser
// recorded no end position report 0, matching the unknown-EndLine convention.
func (s GoSymbol) LineSpan() int {
	if s.EndLine <= 0 || s.Line <= 0 {
		return 0
	}
	return s.EndLine - s.Line + 1
}

// GoFileSymbols is the parsed content of one source file.
type GoFileSymbols struct {
	Path        string // repository-relative path, slash-separated
	Language    string // always "go"
	Package     string // package clause name
	ImportPath  string // module-qualified import path ("" when no go.mod is found)
	Symbols     []GoSymbol
	Imports     []string // imported package paths as written
	ParseMethod string   // always "go_ast"
}

// GoRankedFile couples one file's symbols with deterministic rank metadata.
// The embedded pointer is never nil for files returned by Map.Ranked.
type GoRankedFile struct {
	*GoFileSymbols
	ImportedBy int // number of indexed files importing this file's ImportPath
}

// GoMap projects captured Go syntax in path order without a graph-node budget.
type GoMap struct {
	root      string
	cfg       GoConfig
	snap      *analyze.Snapshot
	source    *GoSource
	ranked    []GoRankedFile
	skipped   []string
	built     bool
	inventory map[string]int64
}

func NewGo(root string, cfg GoConfig) *GoMap { return &GoMap{root: root, cfg: cfg} }
func NewGoSnapshot(snap analyze.Snapshot, cfg GoConfig) *GoMap {
	return &GoMap{root: snap.Root, cfg: cfg, snap: &snap}
}

func (m *GoMap) Build(ctx context.Context) error {
	if m.built {
		return nil
	}
	if m.snap == nil {
		cfg := config.Default()
		cfg.MaxFileBytes = 1_000_000
		if m.cfg.MaxFileSize < 0 {
			cfg.MaxFileBytes = math.MaxInt64 - 1
		} else if m.cfg.MaxFileSize > 0 {
			cfg.MaxFileBytes = int64(m.cfg.MaxFileSize)
		}
		// Metadata retains over-cap files for coverage without reading or
		// parsing their source.
		cfg.Exclude = []string{".git", ".hg", ".svn", "vendor", "node_modules", "testdata"}
		snap, err := analyze.CaptureGo(ctx, m.root, cfg)
		if err != nil {
			return err
		}
		m.snap = &snap
		m.inventory = make(map[string]int64, len(snap.CapturedStamps))
		for path, stamp := range snap.CapturedStamps {
			if !goPathExcluded(path) {
				m.inventory[path] = stamp.Size
			}
		}
	}
	if err := m.snap.EnsureGoSyntax(ctx); err != nil {
		return err
	}
	m.source = &GoSource{Root: m.snap.Root, FileSet: m.snap.GoSyntax.FileSet, snap: m.snap, inventory: m.inventory}
	m.source.initInventory()
	moduleBytes, _ := m.source.ReadFile("go.mod")
	module := repo.ModulePathBytes(moduleBytes)
	var files []*GoFileSymbols
	cap := m.cfg.MaxFileSize
	if cap == 0 {
		cap = 1_000_000
	}
	for _, info := range m.snap.Files {
		if err := ctx.Err(); err != nil {
			return err
		}
		if info.Language != "go" || goPathExcluded(info.Path) {
			continue
		}
		parsed, err := m.source.Syntax(info.Path)
		if err != nil || (cap > 0 && info.Size > int64(cap)) {
			m.skipped = append(m.skipped, info.Path)
			continue
		}
		fs := &GoFileSymbols{Path: info.Path, Language: "go", Package: parsed.Name.Name, ImportPath: importPathFor(module, filepath.ToSlash(filepath.Dir(info.Path))), ParseMethod: "go_ast"}
		for _, imp := range parsed.Imports {
			fs.Imports = append(fs.Imports, strings.Trim(imp.Path.Value, `"`))
		}
		for _, decl := range parsed.Decls {
			switch d := decl.(type) {
			case *ast.FuncDecl:
				fs.Symbols = append(fs.Symbols, funcGoSymbol(m.source.FileSet, d))
			case *ast.GenDecl:
				fs.Symbols = append(fs.Symbols, genGoSymbols(m.source.FileSet, d)...)
			}
		}
		files = append(files, fs)
	}
	for path := range m.inventory {
		if strings.HasSuffix(path, ".go") {
			if _, ok := m.snap.GoSyntax.Files[path]; !ok {
				m.skipped = append(m.skipped, path)
			}
		}
	}
	for _, entry := range m.snap.Status.Skipped {
		path, reason, _ := strings.Cut(entry, " (")
		if strings.HasSuffix(path, ".go") && !goPathExcluded(path) && reason != "excluded)" {
			m.skipped = append(m.skipped, path)
		}
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	m.ranked = rankGoByImports(files)
	sort.Strings(m.skipped)
	m.skipped = slices.Compact(m.skipped)
	m.built = true
	return nil
}

func goPathExcluded(path string) bool {
	parts := strings.Split(filepath.ToSlash(path), "/")
	for _, part := range parts[:len(parts)-1] {
		if strings.HasPrefix(part, ".") || part == "vendor" || part == "node_modules" || part == "testdata" {
			return true
		}
	}
	return false
}

func (m *GoMap) Ranked() []GoRankedFile { return m.ranked }
func (m *GoMap) Skipped() []string      { return append([]string(nil), m.skipped...) }
func (m *GoMap) Source() *GoSource      { return m.source }

// GoSource is the immutable captured inventory accompanying a Go projection.
type GoSource struct {
	index     *goInventory
	Root      string
	FileSet   *token.FileSet
	snap      *analyze.Snapshot
	inventory map[string]int64
}

func NewGoSource(ctx context.Context, root string) (*GoSource, error) {
	m := NewGo(root, GoConfig{})
	if err := m.Build(ctx); err != nil {
		return nil, err
	}
	return m.Source(), nil
}
func (s *GoSource) Syntax(path string) (*ast.File, error) {
	rel, err := s.relative(path)
	if err != nil {
		return nil, err
	}
	file, ok := s.snap.GoSyntax.Files[rel]
	if _, admitted := s.index.entries[rel]; !ok || !admitted {
		return nil, fmt.Errorf("Go syntax capture missing: %s", rel)
	}
	return file, s.snap.GoSyntax.Errors[rel]
}
func (s *GoSource) relative(path string) (string, error) {
	if filepath.IsAbs(path) {
		rel, err := filepath.Rel(s.Root, path)
		if err != nil {
			return "", err
		}
		path = rel
	}
	path = filepath.ToSlash(filepath.Clean(path))
	if path == ".." || strings.HasPrefix(path, "../") {
		return "", fmt.Errorf("source path outside root: %s", path)
	}
	return path, nil
}
func (s *GoSource) ReadFile(path string) ([]byte, error) {
	rel, err := s.relative(path)
	if err != nil {
		return nil, err
	}
	if _, admitted := s.index.entries[rel]; !admitted {
		return nil, fmt.Errorf("source outside captured inventory: %s", rel)
	}
	data, ok := s.snap.Source(rel)
	if !ok {
		return nil, fmt.Errorf("source capture missing: %s", rel)
	}
	return data, nil
}

// Paths returns the source-owned file paths in lexical order.
// Callers must not modify the returned slice.
func (s *GoSource) Paths() []string { return s.index.files }

// rankGoByImports computes ImportedBy counts and returns the path-sorted
// ranked view.
func rankGoByImports(files []*GoFileSymbols) []GoRankedFile {
	importers := make(map[string]int, len(files))
	for _, f := range files {
		for _, imp := range f.Imports {
			importers[imp]++
		}
	}
	out := make([]GoRankedFile, 0, len(files))
	for _, f := range files {
		out = append(out, GoRankedFile{GoFileSymbols: f, ImportedBy: importers[f.ImportPath]})
	}
	return out
}

// ParseCount reports syntax parses performed while constructing this capture.
func (s *GoSource) ParseCount() int { return s.snap.GoSyntax.ParseCount }

func (s *GoSource) FileSize(path string) (int64, bool) {
	rel, err := s.relative(path)
	if err != nil {
		return 0, false
	}
	if s.inventory != nil {
		size, ok := s.inventory[rel]
		return size, ok
	}
	for _, file := range s.snap.Files {
		if file.Path == rel {
			return file.Size, true
		}
	}
	return 0, false
}
