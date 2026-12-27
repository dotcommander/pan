package cli

import (
	"context"
	"errors"

	"github.com/alecthomas/kong"
	"github.com/dotcommander/pan/internal/analyze"
)

// FlowCmd groups bounded execution, dependency, and route evidence.
type FlowCmd struct {
	Entry    EntryCmd        `cmd:"" help:"Entry-point symbols."`
	Imports  ImportsCmd      `cmd:"" help:"Import dependency edges."`
	Calls    CallsCmd        `cmd:"" help:"Call edges for one symbol."`
	Impact   FlowImpactCmd   `cmd:"" help:"Direct incoming callers for one symbol."`
	Graph    FlowGraphCmd    `cmd:"" help:"Deterministic import dependency graph."`
	Endpoint FlowEndpointCmd `cmd:"" help:"Route-to-handler-to-test trace."`
}

type EntryCmd struct{}

func (EntryCmd) Run(kctx *kong.Context, root *Root, deps Deps, ctx context.Context) error {
	snap, err := deps.App.Snapshot(ctx, root.Repo)
	if err != nil {
		return err
	}
	return emit(kctx, root, deps, snap, entrySymbols(snap.Symbols))
}

type ImportsCmd struct {
	Package string `name:"package" help:"Restrict edges to one imported package."`
}

func (c ImportsCmd) Run(kctx *kong.Context, root *Root, deps Deps, ctx context.Context) error {
	snap, err := deps.App.Snapshot(ctx, root.Repo)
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
	snap, edges, err := deps.App.Calls(ctx, root.Repo, c.Symbol, c.Depth)
	if err != nil {
		return emitCallError(kctx, root, deps, c.Symbol, err)
	}
	if root.Format != formatJSON && isTerminalWriter(deps.Out) {
		return writeCallEdges(deps.Out, snap, "CALL EDGES", c.Symbol, edges)
	}
	return emit(kctx, root, deps, snap, edges)
}

type impactOptions struct {
	Selector string `arg:"" help:"Symbol selector."`
	Depth    int    `name:"depth" default:"2" help:"Reserved traversal bound; currently direct callers only; must be positive."`
}

func (o impactOptions) Validate() error {
	if o.Depth < 1 {
		return errors.New("--depth must be positive")
	}
	return nil
}

type FlowImpactCmd struct{ impactOptions }
type ImpactAliasCmd struct{ impactOptions }

func (FlowImpactCmd) Run(kctx *kong.Context, root *Root, deps Deps, ctx context.Context) error {
	return runImpact(kctx, root, deps, ctx, root.Flow.Impact.impactOptions)
}

func (ImpactAliasCmd) Run(kctx *kong.Context, root *Root, deps Deps, ctx context.Context) error {
	return runImpact(kctx, root, deps, ctx, root.Impact.impactOptions)
}

func runImpact(kctx *kong.Context, root *Root, deps Deps, ctx context.Context, opts impactOptions) error {
	snap, edges, err := deps.App.Callers(ctx, root.Repo, opts.Selector, opts.Depth)
	if err != nil {
		return emitCallError(kctx, root, deps, opts.Selector, err)
	}
	if root.Format != formatJSON && isTerminalWriter(deps.Out) {
		return writeCallEdges(deps.Out, snap, "INCOMING CALLERS", opts.Selector, edges)
	}
	return emit(kctx, root, deps, snap, map[string]any{"selector": opts.Selector, "edges": edges})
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
