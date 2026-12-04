package improve

import (
	"context"
	"fmt"
	"go/ast"
	"go/token"
	"os"
	"path/filepath"
	"sort"

	"github.com/dotcommander/pan/internal/analyze"
	"github.com/dotcommander/pan/internal/refevidence"
)

// moduleIndex owns one complete inventory, its captured bytes, and reference
// evidence. Proposal generation retains this view until replacements are ready.
type moduleIndex struct {
	snapshot     analyze.Snapshot
	files        []string
	fset         *token.FileSet
	parsed       map[string]*ast.File
	references   map[string]int
	declarations map[string]int
}

func captureModule(ctx context.Context, root string, exclude []string) (*moduleIndex, error) {
	files, err := listGoFilesContext(ctx, root, exclude)
	if err != nil {
		return nil, err
	}
	snapshot := analyze.Snapshot{Root: root, Status: analyze.Status{Complete: true}, Captured: map[string][]byte{}}
	for _, path := range files {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		rel := relSlash(root, path)
		snapshot.Files = append(snapshot.Files, analyze.File{Path: rel, Language: analyze.LanguageGo, Size: int64(len(data))})
		snapshot.Captured[rel] = data
	}
	return indexModule(ctx, snapshot)
}

func indexModule(ctx context.Context, snapshot analyze.Snapshot) (*moduleIndex, error) {
	if !snapshot.Status.Complete {
		return nil, fmt.Errorf("dead-code detection requires complete Go source coverage")
	}
	if info := snapshot.Status.Snapshot; info != nil && info.Freshness == "stale" {
		return nil, fmt.Errorf("dead-code detection requires current source evidence")
	}
	if err := snapshot.EnsureGoSyntax(ctx); err != nil {
		return nil, err
	}
	evidence, err := refevidence.NewGoSyntax(ctx, snapshot)
	if err != nil {
		return nil, err
	}
	if err := evidence.IndexGo(ctx); err != nil {
		return nil, err
	}
	index := &moduleIndex{
		snapshot:     snapshot,
		fset:         snapshot.GoSyntax.FileSet,
		parsed:       map[string]*ast.File{},
		references:   map[string]int{},
		declarations: map[string]int{},
	}
	for _, source := range snapshot.Files {
		if source.Language != analyze.LanguageGo {
			continue
		}
		path := filepath.Join(snapshot.Root, filepath.FromSlash(source.Path))
		index.files = append(index.files, path)
		file := snapshot.GoSyntax.Files[source.Path]
		index.parsed[path] = file
		for _, decl := range file.Decls {
			for _, candidate := range declCandidates(decl, dummyCandidate) {
				occurrences, _ := evidence.AST(candidate.Name)
				index.references[candidate.Name] = occurrences.Source + occurrences.Tests
				index.declarations[candidate.Name]++
			}
		}
	}
	return index, nil
}

func (i *moduleIndex) deadSymbols() []DeadSymbol {
	dead := collectDeadSymbols(i.snapshot.Root, i.files, i.fset, i)
	sort.Slice(dead, func(a, b int) bool {
		if dead[a].File != dead[b].File {
			return dead[a].File < dead[b].File
		}
		return dead[a].Name < dead[b].Name
	})
	return dead
}
