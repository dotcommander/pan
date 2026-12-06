package analyze

import (
	"context"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"strings"

	"github.com/dotcommander/pan/internal/config"
)

// GoSyntax retains syntax from the capture pass independently of graph budgets.
// Consumers must treat the file set and ASTs as immutable after publication.
type GoSyntax struct {
	FileSet    *token.FileSet
	Files      map[string]*ast.File
	Errors     map[string]error
	ParseCount int
}

func newGoSyntax() *GoSyntax {
	return &GoSyntax{FileSet: token.NewFileSet(), Files: make(map[string]*ast.File), Errors: make(map[string]error)}
}

func (g *GoSyntax) parse(path string, contents []byte, syntaxOnly bool) (*ast.File, error) {
	mode := parser.ParseComments
	if syntaxOnly {
		mode |= parser.SkipObjectResolution
	}
	file, err := parser.ParseFile(g.FileSet, path, contents, mode)
	g.ParseCount++
	g.Files[path] = file
	if err != nil {
		g.Errors[path] = err
	}
	return file, err
}

// EnsureGoSyntax reconstructs syntax once after cache validation. Missing source
// is an error, including when a snapshot was assembled without capture data.
// Call before sharing a reconstructed snapshot with concurrent consumers.
func (s *Snapshot) EnsureGoSyntax(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.GoSyntax != nil {
		return nil
	}
	view := newGoSyntax()
	for _, file := range s.Files {
		if err := ctx.Err(); err != nil {
			return err
		}
		if file.Language != LanguageGo {
			continue
		}
		contents, ok := s.Source(file.Path)
		if !ok {
			return fmt.Errorf("Go syntax capture missing: %s", file.Path)
		}
		view.parse(file.Path, contents, false)
	}
	s.GoSyntax = view
	return nil
}

const (
	defaultGoCaptureMaxFiles      = 100_000
	defaultGoCaptureMaxTotalBytes = 512 << 20
	defaultGoCaptureMaxNodes      = 1_000_000
)

// CaptureGo captures the pipeline's Go syntax and root manifests. Other assets
// remain metadata in CapturedStamps so glob and embed resolution needs no reads.
func CaptureGo(ctx context.Context, root string, cfg config.Config) (Snapshot, error) {
	cfg.MaxFiles = defaultGoCaptureMaxFiles
	cfg.MaxTotalBytes = defaultGoCaptureMaxTotalBytes
	cfg.MaxNodes = defaultGoCaptureMaxNodes
	return build(ctx, root, cfg, false, true)
}

func goProjectionExcludedDir(name string) bool {
	return strings.HasPrefix(name, ".") || name == "vendor" || name == "node_modules" || name == "testdata"
}
