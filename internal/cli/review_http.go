package cli

import (
	"context"
	"fmt"
	"strings"

	"github.com/alecthomas/kong"
	"github.com/dotcommander/pan/internal/review"
)

type ReviewHTTPCmd struct {
	Base    string   `name:"base" required:"" help:"Local Git base commit or ref for the backend routes."`
	Clients []string `name:"client" required:"" sep:"none" help:"Explicit JS/TS checkout root. Repeat for each checkout."`
}

func (c ReviewHTTPCmd) Run(kctx *kong.Context, root *Root, deps Deps, ctx context.Context) error {
	snapshot, report, err := review.ReviewHTTPMultiRoot(ctx, deps.Workspace, root.Repo, c.Base, c.Clients)
	if err != nil {
		return err
	}
	if root.Format == "json" {
		return emit(kctx, root, deps, snapshot, report)
	}
	var buf strings.Builder
	fmt.Fprintf(&buf, "HTTP review against %s\n%s\n", report.BaseCommit, report.Scope)
	for _, change := range report.Changes {
		if change.Kind == "candidate_replacement" {
			fmt.Fprintln(&buf, "Candidate replacement:")
		}
		if change.Before != nil {
			site := change.Before.Site
			fmt.Fprintf(&buf, "Before: %s %s  %s:%d:%d (base)\n", change.Before.Method, traceTerminalText(change.Before.Path), traceTerminalText(site.Path), site.Line, max(1, site.Column))
		}
		if change.After != nil {
			fmt.Fprintf(&buf, "After:  %s %s  %s\n", change.After.Method, traceTerminalText(change.After.Path), traceSourceLink(report.BackendRoot, change.After.Site))
		}
	}
	for _, finding := range report.Findings {
		fmt.Fprintf(&buf, "Inspect: %s %s  %s (%s)\n", finding.Request.Method, traceTerminalText(finding.Request.Path), traceSourceLink(finding.Root, finding.Request.Site), strings.ReplaceAll(finding.Kind, "_", " "))
	}
	if len(report.Changes) == 0 && len(report.Findings) == 0 {
		fmt.Fprintln(&buf, "No supported route changes or client findings in inspected source.")
	}
	for _, coverage := range report.Coverage {
		if coverage.State != "inspected" {
			fmt.Fprintf(&buf, "Coverage: %s %s\n", coverage.State, traceTerminalText(coverage.Root))
		}
	}
	if len(snapshot.Status.Limits) > 0 {
		fmt.Fprintf(&buf, "Coverage: %s. Use --format json for details.\n", traceTerminalText(strings.Join(snapshot.Status.Limits, "; ")))
	}
	_, err = fmt.Fprint(deps.Out, buf.String())
	return err
}
