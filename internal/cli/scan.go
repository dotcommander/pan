package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/alecthomas/kong"
	"github.com/dotcommander/pan/internal/analyze"
	"github.com/dotcommander/pan/internal/config"
	"github.com/dotcommander/pan/internal/scan"
)

// ScanCmd groups bounded repository inventory and discovery surfaces.
type ScanCmd struct {
	Overview  OverviewCmd  `cmd:"" help:"Repository and symbol counts."`
	Files     FilesCmd     `cmd:"" help:"File inventory."`
	Symbols   SymbolsCmd   `cmd:"" help:"Symbol inventory."`
	Risks     RisksCmd     `cmd:"" help:"Risk-ranked review queue."`
	Surface   SurfaceCmd   `cmd:"" help:"Public surface inventory."`
	Structure StructureCmd `cmd:"" help:"Architectural boundaries, entries, and dependency edges for restructure review."`
	Graph     GraphCmd     `cmd:"" help:"Degree-ranked hubs and cycles over the evidence graph."`
	Effects   EffectsCmd   `cmd:"" help:"Side-effect and trust boundaries."`
	Hygiene   HygieneCmd   `cmd:"" help:"Git hygiene inventory."`
	Changes   ChangesCmd   `cmd:"" help:"Change evidence over history."`
	Diff      DiffCmd      `cmd:"" help:"Symbol-level change overlay over a git range."`
	Orphans   OrphansCmd   `cmd:"" help:"Lexical zero-reference symbol candidates."`
	Inventory InventoryCmd `cmd:"" help:"Boundary-owner inventory."`
	Doctor    DoctorCmd    `cmd:"" help:"Analyzer health check."`
	Git       GitScanCmd   `cmd:"" help:"Read-only Git worktree and outgoing-content evidence."`
}

// OrphansCmd is `pan scan orphans`.
type OrphansCmd struct {
	Top               int  `name:"top" default:"50" help:"Maximum zero-reference candidates to list; 0 uses the bounded maximum."`
	IncludeUnexported bool `name:"include-unexported" help:"Include unexported package-level declarations with zero module-wide references."`
}

func (c OrphansCmd) Validate() error { return validateTop(c.Top) }

func (c OrphansCmd) Run(kctx *kong.Context, root *Root, deps Deps, ctx context.Context) error {
	snap, result, err := scan.OrphansWithLSP(ctx, deps.Workspace, root.Repo, c.Top, c.IncludeUnexported)
	if err != nil {
		return err
	}
	return emit(kctx, root, deps, snap, result)
}

// InventoryCmd is `pan scan inventory`.
type InventoryCmd struct {
	Boundary string `name:"boundary" required:"" help:"Boundary name, such as Postgres, filesystem, HTTP, or subprocess."`
	Top      int    `name:"top" default:"50" help:"Maximum owners to list; 0 uses the bounded maximum."`
}

func (c InventoryCmd) Validate() error { return validateTop(c.Top) }

func (c InventoryCmd) Run(kctx *kong.Context, root *Root, deps Deps, ctx context.Context) error {
	snap, err := deps.Workspace.Snapshot(ctx, root.Repo)
	if err != nil {
		return err
	}
	result, err := scan.Inventory(ctx, snap, c.Boundary, c.Top)
	if err != nil {
		return err
	}
	return emit(kctx, root, deps, snap, result)
}

// validateTop rejects negative --top values; zero lists all entries.
func validateTop(top int) error {
	if top < 0 {
		return errors.New("--top must not be negative")
	}
	return nil
}

// OverviewCmd is `pan scan overview`.
type OverviewCmd struct{}

// Run executes `pan scan overview`.
func (OverviewCmd) Run(kctx *kong.Context, root *Root, deps Deps, ctx context.Context) error {
	snap, err := deps.Workspace.Snapshot(ctx, root.Repo)
	if err != nil {
		return err
	}
	report := scan.Overview(snap)
	if root.Format == formatJSON || !isTerminalWriter(deps.Out) {
		return emit(kctx, root, deps, snap, report)
	}
	return writeOverview(deps.Out, snap, report)
}

// FilesCmd is `pan scan files`.
type FilesCmd struct {
	Top int `name:"top" default:"50" help:"Maximum files to list; 0 lists all."`
}

// Validate rejects negative --top values.
func (c FilesCmd) Validate() error {
	return validateTop(c.Top)
}

// Run executes `pan scan files`.
func (c FilesCmd) Run(kctx *kong.Context, root *Root, deps Deps, ctx context.Context) error {
	snap, err := deps.Workspace.Snapshot(ctx, root.Repo)
	if err != nil {
		return err
	}
	return emit(kctx, root, deps, snap, limitFiles(snap.Files, c.Top))
}

// SymbolsCmd is `pan scan symbols`.
type SymbolsCmd struct {
	Query string `name:"query" help:"Case-insensitive substring filter on symbol names."`
	Top   int    `name:"top" default:"50" help:"Maximum symbols to list; 0 lists all."`
}

// Validate rejects negative --top values.
func (c SymbolsCmd) Validate() error {
	return validateTop(c.Top)
}

// Run executes `pan scan symbols`.
func (c SymbolsCmd) Run(kctx *kong.Context, root *Root, deps Deps, ctx context.Context) error {
	snap, err := deps.Workspace.Snapshot(ctx, root.Repo)
	if err != nil {
		return err
	}
	symbols := filterSymbols(snap.Symbols, c.Query, c.Top)
	return emit(kctx, root, deps, snap, symbols)
}

// RisksCmd is `pan scan risks`.
type RisksCmd struct {
	AuditScope
	IncludeClass []string    `name:"include-class" help:"Also admit a non-production file class (repeatable, or all)."`
	Detail       detailLevel `name:"detail" default:"compact" enum:"compact,evidence,paths" help:"Output detail: compact, evidence, or paths."`
}

func (c RisksCmd) Validate() error {
	if err := c.options().Validate(); err != nil {
		return err
	}
	return validateDetail(c.Detail)
}

func (c RisksCmd) Run(kctx *kong.Context, root *Root, deps Deps, ctx context.Context) error {
	opts := c.options()
	snap, err := deps.Workspace.Snapshot(ctx, root.Repo)
	if err != nil {
		return err
	}
	risks, err := scan.RiskWithOptions(ctx, scan.FilterSnapshot(snap, opts), opts.Limit, scan.RiskOptions{IncludeClasses: opts.IncludeClasses})
	if err != nil {
		return err
	}
	if root.Format == formatJSON || !isTerminalWriter(deps.Out) {
		return emit(kctx, root, deps, snap, projectRiskReport(risks, c.Detail))
	}
	return writeRisks(deps.Out, snap, risks, c.Detail)
}

// SurfaceCmd is `pan scan surface`.
type SurfaceCmd struct {
	AuditScope
}

func (c SurfaceCmd) Validate() error { return c.Options().Validate() }

func (c SurfaceCmd) Run(kctx *kong.Context, root *Root, deps Deps, ctx context.Context) error {
	opts := c.Options()
	snap, err := deps.Workspace.Snapshot(ctx, root.Repo)
	if err != nil {
		return err
	}
	surface, err := scan.Surface(ctx, scan.FilterSnapshot(snap, opts), opts.Limit)
	if err != nil {
		return err
	}
	return emit(kctx, root, deps, snap, surface)
}

// StructureCmd is `pan scan structure`.
type StructureCmd struct {
	AuditScope
	Boundary []string `name:"boundary" help:"Declare one boundary as path=kind (repeatable; replaces config and inference). Kinds: app, core, feature, shared, test."`
}

func (c StructureCmd) Run(kctx *kong.Context, root *Root, deps Deps, ctx context.Context) error {
	override, err := scan.ParseBoundaryFlags(c.Boundary)
	if err != nil {
		return err
	}
	opts := c.Options()
	if err := opts.Validate(); err != nil {
		return err
	}
	cfg := deps.Workspace.SourceConfig(ctx, root.Repo)
	snap, err := deps.Workspace.SnapshotWithConfig(ctx, root.Repo, cfg)
	if err != nil {
		return err
	}
	rules := cfg.Structure
	if override != nil {
		if err := override.Validate(); err != nil {
			return fmt.Errorf("structure override: %w", err)
		}
		rules = *override
	}
	report, err := scan.Structure(ctx, scan.FilterSnapshot(snap, opts), rules, opts.Limit)
	if err != nil {
		return err
	}
	return emit(kctx, root, deps, snap, report)
}

// GraphCmd is `pan scan graph`.
type GraphCmd struct {
	Top int `name:"top" default:"25" help:"Maximum hubs to list by total degree; 0 uses the bounded default."`
}

func (c GraphCmd) Validate() error { return validateTop(c.Top) }

func (c GraphCmd) Run(kctx *kong.Context, root *Root, deps Deps, ctx context.Context) error {
	snap, err := deps.Workspace.Snapshot(ctx, root.Repo)
	if err != nil {
		return err
	}
	report, err := scan.Graph(ctx, snap, c.Top)
	if err != nil {
		return err
	}
	return emit(kctx, root, deps, snap, report)
}

// EffectsCmd is `pan scan effects`.
type EffectsCmd struct {
	AuditScope
	Kind      string `name:"kind" help:"Restrict effects to one kind."`
	PathsOnly bool   `name:"paths-only" help:"Emit only matching file paths, without the pan envelope."`
}

func (c EffectsCmd) Validate() error {
	if err := validateTop(c.Top); err != nil {
		return err
	}
	return (scan.EffectsOptions{Limit: c.Top, Kind: c.Kind, Language: c.Language}).Validate()
}

func (c EffectsCmd) Run(kctx *kong.Context, root *Root, deps Deps, ctx context.Context) error {
	opts := c.Options()
	snap, err := deps.Workspace.Snapshot(ctx, root.Repo)
	if err != nil {
		return err
	}
	filtered := scan.FilterSnapshot(snap, opts)
	effects, err := scan.EffectsWithOptions(ctx, filtered, scan.EffectsOptions{Limit: opts.Limit, Kind: c.Kind, Language: opts.Language})
	if err != nil {
		return err
	}
	scan.ApplyRankingEffectScores(&effects, filtered)
	if c.PathsOnly {
		return writeEffectPaths(deps.Out, root.Format, effects.EffectPaths())
	}
	return emit(kctx, root, deps, snap, effects)
}

func (c RisksCmd) options() scan.AuditOptions {
	options := c.Options()
	options.IncludeClasses = c.IncludeClass
	return options
}

func writeEffectPaths(out io.Writer, format string, paths []string) error {
	if format == formatJSON {
		encoder := json.NewEncoder(out)
		encoder.SetIndent("", "  ")
		return encoder.Encode(paths)
	}
	for _, item := range paths {
		if _, err := fmt.Fprintln(out, item); err != nil {
			return err
		}
	}
	return nil
}

// HygieneCmd is `pan scan hygiene`.
type HygieneCmd struct{}

// Run executes `pan scan hygiene`.
func (HygieneCmd) Run(kctx *kong.Context, root *Root, deps Deps, ctx context.Context) error {
	snap, err := deps.Workspace.Snapshot(ctx, root.Repo)
	if err != nil {
		return err
	}
	hygiene := scan.Hygiene(ctx, snap.Root, snap)
	if root.Format != formatJSON && isTerminalWriter(deps.Out) {
		return writeHygiene(deps.Out, snap, hygiene)
	}
	return emit(kctx, root, deps, snap, hygiene)
}

// ChangesCmd is `pan scan changes`.
type ChangesCmd struct {
	Days int `name:"days" default:"30" help:"History window in days; 0 uses the default window."`
	Top  int `name:"top" default:"20" help:"Maximum churn files to list; 0 lists all."`
}

// Validate rejects negative --days or --top values.
func (c ChangesCmd) Validate() error {
	if c.Days < 0 {
		return errors.New("--days must not be negative")
	}
	return validateTop(c.Top)
}

// Run executes `pan scan changes`.
func (c ChangesCmd) Run(kctx *kong.Context, root *Root, deps Deps, ctx context.Context) error {
	snap, err := deps.Workspace.Snapshot(ctx, root.Repo)
	if err != nil {
		return err
	}
	changes := scan.ChangesForSnapshot(ctx, snap.Root, snap, c.Days, c.Top, time.Time{})
	if root.Format != formatJSON && isTerminalWriter(deps.Out) {
		return writeChanges(deps.Out, snap, changes)
	}
	return emit(kctx, root, deps, snap, changes)
}

// DiffCmd is `pan scan diff`: the symbol-level structural overlay over one
// git range. No revision selects the working tree against HEAD; "A..B"
// compares two committed revisions; one other rev R selects R..HEAD.
type DiffCmd struct {
	Rev string `arg:"" optional:"" help:"Git range: empty or HEAD diffs the working tree; A..B compares commits; R selects R..HEAD."`
	Top int    `name:"top" default:"50" help:"Maximum changed files to list; 0 lists all."`
}

// Validate rejects negative --top values and invalid revision selectors.
func (c DiffCmd) Validate() error {
	if err := validateTop(c.Top); err != nil {
		return err
	}
	return scan.ValidateDiffRange(c.Rev)
}

// Run executes `pan scan diff`.
func (c DiffCmd) Run(kctx *kong.Context, root *Root, deps Deps, ctx context.Context) error {
	if err := scan.ValidateDiffRange(c.Rev); err != nil {
		return err
	}
	snap, err := deps.Workspace.Snapshot(ctx, root.Repo)
	if err != nil {
		return err
	}
	report, err := scan.StructuralDiff(ctx, snap.Root, c.Rev, scan.DiffOptions{Top: c.Top})
	if err != nil {
		return err
	}
	return emit(kctx, root, deps, snap, report)
}

// DoctorCmd is `pan scan doctor`: the deterministic local readiness check
// over configuration source, git availability, and one bounded analysis pass.
type DoctorCmd struct {
	JSON bool `name:"json" help:"Emit the bare doctor report."`
}

// Run executes `pan scan doctor`.
func (c DoctorCmd) Run(kctx *kong.Context, root *Root, deps Deps, ctx context.Context) error {
	snap, err := deps.Workspace.Snapshot(ctx, root.Repo)
	if err != nil {
		return err
	}
	source, path := config.State()
	report := scan.Doctor(ctx, snap.Root, snap, source, path)
	if c.JSON {
		return json.NewEncoder(deps.Out).Encode(report)
	}
	if root.Format != formatJSON && isTerminalWriter(deps.Out) {
		return writeDoctor(deps.Out, snap, report)
	}
	return emit(kctx, root, deps, snap, report)
}

func limitFiles(files []analyze.File, top int) []analyze.File {
	if top > 0 && len(files) > top {
		return files[:top]
	}
	return files
}

func filterSymbols(symbols []analyze.Symbol, query string, top int) []analyze.Symbol {
	var result []analyze.Symbol
	needle := strings.ToLower(query)
	for _, symbol := range symbols {
		if query == "" || strings.Contains(strings.ToLower(symbol.Name), needle) {
			result = append(result, symbol)
			if top > 0 && len(result) == top {
				break
			}
		}
	}
	return result
}
