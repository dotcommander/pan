package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/alecthomas/kong"
	"github.com/dotcommander/pan/internal/analyze"
	"github.com/dotcommander/pan/internal/eval"
	"github.com/dotcommander/pan/internal/review"
	"github.com/dotcommander/pan/internal/sys"
)

// ReviewCmd groups structured audit packets and reports.
type ReviewCmd struct {
	Brief   ReviewBriefCmd   `cmd:"" help:"Bounded audit first-read brief."`
	Report  ReviewReportCmd  `cmd:"" help:"Full audit report."`
	Trace   ReviewTraceCmd   `cmd:"" help:"Trace callers, tests, and optional HTTP consumers before changing a Go function."`
	HTTP    ReviewHTTPCmd    `cmd:"" help:"Review changed backend routes and affected calls across selected JS/TS roots."`
	Impact  ReviewImpactCmd  `cmd:"" help:"Review downstream impact of a Go interface change."`
	Eval    ReviewEvalCmd    `cmd:"" help:"Evaluate an outcome ledger against report documents."`
	Receipt ReviewReceiptCmd `cmd:"" help:"Validate a host-agent execution receipt against a selection document."`
}

// ReviewBriefCmd is `pan review brief`.
type ReviewBriefCmd struct {
	AuditScope
	IncludePath        []string `name:"include-path" help:"Admit an exact repository-relative file (repeatable)."`
	HistoryWindow      int      `name:"history-window" help:"Include bounded Git history from this many commits; 0 omits it."`
	RefactorSignatures bool     `name:"refactor-signatures" help:"Include exact duplicate Go function-body signatures."`
}

func (c ReviewBriefCmd) Validate() error {
	o := c.Options()
	o.IncludePaths = c.IncludePath
	o.HistoryWindow = c.HistoryWindow
	o.RefactorSignatures = c.RefactorSignatures
	return o.Validate()
}

func (c ReviewBriefCmd) Run(kctx *kong.Context, root *Root, deps Deps, ctx context.Context) error {
	o := c.Options()
	o.IncludePaths = c.IncludePath
	o.HistoryWindow = c.HistoryWindow
	o.RefactorSignatures = c.RefactorSignatures
	snap, result, err := review.BuildReviewBrief(ctx, deps.Workspace, root.Repo, o)
	if err != nil {
		return err
	}
	if root.Format != formatJSON && isTerminalWriter(deps.Out) {
		return writeReviewBrief(deps.Out, snap, result)
	}
	return emit(kctx, root, deps, snap, result)
}

// ReviewReportCmd is `pan review report`.
type ReviewReportCmd struct {
	Top       int      `name:"top" default:"25" help:"Maximum read-queue entries; 0 lists all (bounded at 100)."`
	MaxBytes  int64    `name:"max-bytes" default:"1048576" help:"Maximum bytes read from each report source file."`
	Days      int      `name:"days" default:"30" help:"Git history window in days."`
	Patterns  string   `name:"patterns" type:"path" help:"Local JSON catalog of custom risk patterns."`
	Focus     string   `name:"focus" help:"Case-insensitive regular expression over selected rows."`
	Include   []string `name:"include" sep:"," help:"Path glob to include; repeat or comma-separate."`
	Exclude   []string `name:"exclude" sep:"," help:"Path glob to exclude; repeat or comma-separate."`
	Inventory string   `name:"inventory" help:"Canonical review lane to retain."`
	WhyTop    int      `name:"why-top" help:"Include rationale for this many selected rows."`
	Markdown  bool     `name:"markdown" help:"Emit the report body as Markdown instead of the envelope."`
	JSON      bool     `name:"json" help:"Emit the bare pan.review-report/v1 document instead of the envelope."`
	Summary   bool     `name:"summary" help:"Emit the compact summary format."`
	Cull      bool     `name:"cull" help:"Append the deterministic cull ledger separating production rows from test, docs, generated, and low-signal lanes."`
	Output    string   `name:"output" short:"o" aliases:"out" default:"-" help:"Write the report body to this path; - writes stdout."`
	Preview   bool     `name:"preview" help:"Emit the provider-free pan.review-selection/v1 document to stdout."`
}

// Validate rejects conflicting format flags and an empty output path.
func (c ReviewReportCmd) Validate() error {
	if c.Preview {
		if conflicts := c.previewConflicts(); len(conflicts) > 0 {
			return fmt.Errorf("--preview cannot be combined with %s", strings.Join(conflicts, ", "))
		}
	}
	if err := validateTop(c.Top); err != nil {
		return err
	}
	switch {
	case c.Markdown && c.JSON:
		return errors.New("--markdown and --json are mutually exclusive")
	case c.Days <= 0:
		return errors.New("--days must be positive")
	case c.MaxBytes <= 0:
		return errors.New("--max-bytes must be positive")
	}
	if err := (review.Options{Top: c.Top, Focus: c.Focus, Include: c.Include, Exclude: c.Exclude, Inventory: c.Inventory, WhyTop: c.WhyTop}).Validate(); err != nil {
		return err
	}
	if c.Output == "" {
		return errors.New("--output must be a path or -")
	}
	return nil
}

func (c ReviewReportCmd) previewConflicts() []string {
	var conflicts []string
	for _, flag := range []struct {
		name    string
		enabled bool
	}{
		{"--markdown", c.Markdown},
		{"--json", c.JSON},
		{"--summary", c.Summary},
		{"--cull", c.Cull},
		{"--output", c.Output != "-"},
	} {
		if flag.enabled {
			conflicts = append(conflicts, flag.name)
		}
	}
	return conflicts
}

// Run executes `pan review report`.
func (c ReviewReportCmd) Run(kctx *kong.Context, root *Root, deps Deps, ctx context.Context) error {
	if c.Preview {
		return c.runPreview(root, deps, ctx)
	}
	snap, report, err := review.BuildReport(ctx, deps.Workspace, root.Repo, c.options())
	if err != nil {
		return err
	}
	return c.writeReport(kctx, root, deps, snap, report)
}

func (c ReviewReportCmd) options() review.ReportOptions {
	return review.ReportOptions{
		Review:   review.Options{Top: c.Top, Focus: c.Focus, Include: c.Include, Exclude: c.Exclude, Inventory: c.Inventory, WhyTop: c.WhyTop},
		Days:     c.Days,
		MaxBytes: c.MaxBytes,
		Patterns: c.Patterns,
	}
}

func (c ReviewReportCmd) runPreview(root *Root, deps Deps, ctx context.Context) error {
	if root.Artifact != "" {
		return errors.New("--preview cannot be combined with --artifact")
	}
	_, document, err := review.BuildSelectionDocument(ctx, deps.Workspace, root.Repo, c.options())
	if err != nil {
		return err
	}
	body, err := document.Bytes()
	if err != nil {
		return err
	}
	_, err = deps.Out.Write(body)
	return err
}

func (c ReviewReportCmd) writeReport(kctx *kong.Context, root *Root, deps Deps, snap analyze.Snapshot, report review.Report) error {
	if c.Cull {
		report.CullLedger = review.BuildCullLedger(report.ReadQueue)
	}
	if !c.Markdown && !c.JSON && !c.Summary && c.Output == "-" {
		return emit(kctx, root, deps, snap, report)
	}
	body, err := c.reportBody(snap.Root, report)
	if err != nil {
		return err
	}
	if c.Output == "-" {
		_, err = deps.Out.Write(body)
		return err
	}
	if err := writeFileBody(c.Output, body); err != nil {
		return err
	}
	return emitResult(kctx, root, deps, snap.Root, map[string]any{outputKey: c.Output, "format": c.outputFormat()})
}

func (c ReviewReportCmd) outputFormat() string {
	if c.JSON {
		return formatJSON
	}
	return "markdown"
}

func (c ReviewReportCmd) reportBody(root string, report review.Report) ([]byte, error) {
	switch {
	case c.Summary && !c.JSON:
		return []byte(review.RenderSummary(root, report)), nil
	case c.Summary:
		body, err := json.MarshalIndent(review.NewSummary(report), "", "  ")
		if err != nil {
			return nil, fmt.Errorf("encode review summary: %w", err)
		}
		return append(body, '\n'), nil
	case c.Markdown:
		return []byte(review.RenderMarkdown(root, report)), nil
	default:
		return review.NewDocument(c.Top, report).Bytes()
	}
}

// writeFileBody writes one report body to path with conservative permissions.
func writeFileBody(path string, body []byte) error {
	return sys.Write(path, body, 0o600)
}

// ReviewEvalCmd is `pan review eval`: evaluate explicit local outcome
// ledgers against explicit local report documents. It reads only the named
// paths, never contacts a provider, and never inspects a repository.
type ReviewEvalCmd struct {
	Reports  []string `name:"report" required:"" sep:"," help:"Report document path from 'review report --json'; repeat or comma-separate."`
	Outcomes string   `name:"outcomes" required:"" type:"path" help:"Outcome JSONL ledger path."`
	Markdown bool     `name:"markdown" help:"Emit privacy-minimal Markdown instead of JSON."`
	JSON     bool     `name:"json" help:"Emit the versioned pan.eval/v1 JSON document."`
	Output   string   `name:"output" short:"o" default:"-" help:"Write the evaluation to this path; - writes stdout."`
}

// Validate requires exactly one output format and non-empty paths.
func (c ReviewEvalCmd) Validate() error {
	if c.JSON == c.Markdown {
		return errors.New("review eval requires exactly one of --json or --markdown")
	}
	if c.Output == "" {
		return errors.New("--output must be a path or -")
	}
	for _, report := range c.Reports {
		if report == "" {
			return errors.New("--report paths must not be empty")
		}
	}
	return nil
}

// Run executes `pan review eval`.
func (c ReviewEvalCmd) Run(kctx *kong.Context, root *Root, deps Deps, ctx context.Context) error {
	if err := rejectOutputAlias(c.Output, "evaluation", append([]string{c.Outcomes}, c.Reports...)...); err != nil {
		return err
	}
	result, err := eval.Evaluate(ctx, c.Outcomes, c.Reports)
	if err != nil {
		return err
	}
	var body []byte
	if c.Markdown {
		body = []byte(eval.RenderMarkdown(result))
	} else {
		body, err = json.Marshal(result)
		if err != nil {
			return fmt.Errorf("encode evaluation: %w", err)
		}
		body = append(body, '\n')
	}
	if c.Output == "-" {
		_, err = deps.Out.Write(body)
		return err
	}
	if err := writeFileBody(c.Output, body); err != nil {
		return err
	}
	return nil
}

// rejectOutputAlias refuses an output path that aliases one of the named
// inputs, so a run can never destroy the documents it is reading. label
// names the command surface in the error message.
func rejectOutputAlias(out, label string, inputs ...string) error {
	if out == "-" {
		return nil
	}
	outputPath, err := filepath.Abs(filepath.Clean(out))
	if err != nil {
		return fmt.Errorf("resolve %s output: %w", label, err)
	}
	outputInfo, outputErr := os.Stat(outputPath)
	if outputErr != nil && !os.IsNotExist(outputErr) {
		return fmt.Errorf("stat %s output: %w", label, outputErr)
	}
	for _, input := range inputs {
		inputPath, err := filepath.Abs(filepath.Clean(input))
		if err != nil {
			return fmt.Errorf("resolve %s input: %w", label, err)
		}
		if inputPath == outputPath {
			return fmt.Errorf("%s output aliases an input", label)
		}
		if outputErr != nil {
			continue
		}
		inputInfo, err := os.Stat(inputPath)
		if err == nil && os.SameFile(outputInfo, inputInfo) {
			return fmt.Errorf("%s output aliases an input", label)
		}
	}
	return nil
}

// ReviewReceiptCmd is `pan review receipt`: validate one host-agent
// execution receipt against one selection document. It reads only the two
// named paths, never contacts a provider, and never inspects a repository.
// Omitted selected rows surface as partial coverage in the validated
// receipt; stale, unknown, duplicate, and malformed receipts fail with an
// error instead of reading as complete.
type ReviewReceiptCmd struct {
	Selection string `name:"selection" required:"" type:"path" help:"Selection document path from 'review report --preview'."`
	Receipt   string `name:"receipt" required:"" type:"path" help:"Execution receipt JSON path produced by the host agent."`
	Markdown  bool   `name:"markdown" help:"Emit a Markdown coverage summary instead of the validated receipt JSON."`
	JSON      bool   `name:"json" help:"Emit the validated pan.review-execution/v1 receipt."`
	Output    string `name:"output" short:"o" aliases:"out" default:"-" help:"Write the validation result to this path; - writes stdout."`
}

// Validate requires exactly one output format and a non-empty output path.
func (c ReviewReceiptCmd) Validate() error {
	if c.JSON == c.Markdown {
		return errors.New("review receipt requires exactly one of --json or --markdown")
	}
	if c.Output == "" {
		return errors.New("--output must be a path or -")
	}
	return nil
}

// Run executes `pan review receipt`.
func (c ReviewReceiptCmd) Run(kctx *kong.Context, root *Root, deps Deps, _ context.Context) error {
	if err := rejectOutputAlias(c.Output, "receipt", c.Selection, c.Receipt); err != nil {
		return err
	}
	receipt, err := review.ValidateExecutionReceipt(c.Selection, c.Receipt)
	if err != nil {
		return err
	}
	var body []byte
	if c.Markdown {
		body = []byte(review.RenderExecutionReceiptMarkdown(receipt))
	} else {
		body, err = json.Marshal(receipt)
		if err != nil {
			return fmt.Errorf("encode execution receipt: %w", err)
		}
		body = append(body, '\n')
	}
	if c.Output == "-" {
		_, err = deps.Out.Write(body)
		return err
	}
	outputPath, err := filepath.Abs(filepath.Clean(c.Output))
	if err != nil {
		return fmt.Errorf("resolve receipt output: %w", err)
	}
	return writeFileBody(outputPath, body)
}
