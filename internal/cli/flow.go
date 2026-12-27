package cli

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/alecthomas/kong"
	"github.com/dotcommander/pan/internal/analyze"
	"github.com/dotcommander/pan/internal/codemap"
	"github.com/dotcommander/pan/internal/retrieval"
	"github.com/dotcommander/pan/internal/sys"
)

// FlowCmd groups bounded execution, dependency, and route evidence.
type FlowCmd struct {
	Entry    EntryCmd        `cmd:"" help:"Entry-point symbols."`
	Imports  ImportsCmd      `cmd:"" help:"Import dependency edges."`
	Calls    CallsCmd        `cmd:"" help:"Call edges for one symbol."`
	Callers  FlowCallersCmd  `cmd:"" help:"Direct incoming callers for one symbol."`
	Graph    FlowGraphCmd    `cmd:"" help:"Deterministic import dependency graph."`
	Endpoint FlowEndpointCmd `cmd:"" help:"Route-to-handler-to-test trace."`
}

type EntryCmd struct{}

func (EntryCmd) Run(kctx *kong.Context, root *Root, deps Deps, ctx context.Context) error {
	snap, err := deps.Workspace.Snapshot(ctx, root.Repo)
	if err != nil {
		return err
	}
	return emit(kctx, root, deps, snap, entrySymbols(snap.Symbols))
}

type ImportsCmd struct {
	Package string `name:"package" help:"Restrict edges to one imported package."`
}

func (c ImportsCmd) Run(kctx *kong.Context, root *Root, deps Deps, ctx context.Context) error {
	snap, err := deps.Workspace.Snapshot(ctx, root.Repo)
	if err != nil {
		return err
	}
	return emit(kctx, root, deps, snap, importEdges(snap.Edges, c.Package))
}

type CallsCmd struct {
	Symbol string `arg:"" help:"Symbol selector."`
	Depth  int    `name:"depth" default:"2" help:"Reserved traversal bound; currently direct edges only; must be positive."`
}

func (c CallsCmd) Validate() error {
	if c.Depth < 1 {
		return errors.New("--depth must be positive")
	}
	return nil
}

func (c CallsCmd) Run(kctx *kong.Context, root *Root, deps Deps, ctx context.Context) error {
	snap, err := deps.Workspace.Snapshot(ctx, root.Repo)
	if err != nil {
		return err
	}
	snap, edges, err := retrieval.SelectCallEdges(snap, c.Symbol, c.Depth, false)
	if err != nil {
		return emitCallError(kctx, root, deps, c.Symbol, err)
	}
	if root.Format != formatJSON && isTerminalWriter(deps.Out) {
		return writeCallEdges(deps.Out, snap, "CALL EDGES", c.Symbol, edges)
	}
	return emit(kctx, root, deps, snap, edges)
}

type FlowCallersCmd struct {
	Selector string `arg:"" help:"Symbol selector."`
	Depth    int    `name:"depth" default:"2" help:"Reserved traversal bound; currently direct callers only; must be positive."`
}

func (c FlowCallersCmd) Validate() error {
	if c.Depth < 1 {
		return errors.New("--depth must be positive")
	}
	return nil
}

func (c FlowCallersCmd) Run(kctx *kong.Context, root *Root, deps Deps, ctx context.Context) error {
	snap, err := deps.Workspace.Snapshot(ctx, root.Repo)
	if err != nil {
		return err
	}
	snap, edges, err := retrieval.SelectCallEdges(snap, c.Selector, c.Depth, true)
	if err != nil {
		return emitCallError(kctx, root, deps, c.Selector, err)
	}
	if root.Format != formatJSON && isTerminalWriter(deps.Out) {
		return writeCallEdges(deps.Out, snap, "INCOMING CALLERS", c.Selector, edges)
	}
	return emit(kctx, root, deps, snap, map[string]any{"selector": c.Selector, "edges": edges})
}

// FlowGraphCmd is `pan flow graph`.
type FlowGraphCmd struct {
	Package string `name:"package" help:"Restrict graph to an importing or imported package."`
}

func (c FlowGraphCmd) Run(kctx *kong.Context, root *Root, deps Deps, ctx context.Context) error {
	snap, err := deps.Workspace.Snapshot(ctx, root.Repo)
	if err != nil {
		return err
	}
	return emit(kctx, root, deps, snap, retrieval.ImportGraphEdges(snap, c.Package))
}

// FlowEndpointCmd is `pan flow endpoint`.
type FlowEndpointCmd struct {
	Route string `arg:"" help:"Route pattern, for example GET /health or /health."`
}

func (c FlowEndpointCmd) Validate() error { return requireNonBlank(c.Route, "route") }

func (c FlowEndpointCmd) Run(kctx *kong.Context, root *Root, deps Deps, ctx context.Context) error {
	snap, err := deps.Workspace.Snapshot(ctx, root.Repo)
	if err != nil {
		return err
	}
	ranked, _, err := retrieval.MapInputs(ctx, snap, codemap.Options{})
	if err != nil {
		return err
	}
	result, err := retrieval.Endpoint(ctx, snap, ranked, c.Route)
	if err != nil {
		return err
	}
	return emit(kctx, root, deps, snap, result)
}

func entrySymbols(symbols []analyze.Symbol) []analyze.Symbol {
	var entries []analyze.Symbol
	for _, symbol := range symbols {
		if symbol.Name == "main" {
			entries = append(entries, symbol)
		}
	}
	return entries
}

func importEdges(edges []analyze.Edge, pkg string) []analyze.Edge {
	var result []analyze.Edge
	for _, edge := range edges {
		if edge.Kind == "imports" && (pkg == "" || edge.To == pkg) {
			result = append(result, edge)
		}
	}
	return result
}

func captureSnapshot(ws analyze.Workspace) func(context.Context, string) (analyze.Snapshot, error) {
	return func(ctx context.Context, target string) (analyze.Snapshot, error) {
		snap, err := analyze.Capture(ctx, target, ws.Config)
		if err != nil {
			return snap, err
		}
		snap.Status.Snapshot = &analyze.SnapshotInfo{
			ID:        analyze.SnapshotID(ws.Config, snap, analyze.ManifestFromSnapshot(snap)),
			Source:    "live",
			Freshness: "verified_at_start",
			CheckedAt: time.Now().UTC(),
		}
		return snap, nil
	}
}

func traceBriefGit(ctx context.Context, root string) retrieval.GitState {
	return retrieval.BriefGitState(ctx, root, sys.Limits{StdoutBytes: 8 << 20, StderrBytes: 64 << 10})
}

func _() { _ = strings.TrimSpace }
