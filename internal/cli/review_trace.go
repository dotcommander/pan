package cli

import (
	"context"
	"fmt"
	"io"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"

	"github.com/alecthomas/kong"
	"github.com/dotcommander/pan/internal/analyze"
	"github.com/dotcommander/pan/internal/retrieval"
)

// ReviewTraceCmd finds source evidence for a potential function change.
type ReviewTraceCmd struct {
	Selector string   `arg:"" help:"Go function or method selector."`
	Intent   string   `help:"Proposed change used to recommend one Go test."`
	Clients  []string `name:"client" sep:"none" help:"Explicit JS/TS client checkout root. Repeat for each checkout."`
}

func (c ReviewTraceCmd) Run(kctx *kong.Context, root *Root, deps Deps, ctx context.Context) error {
	snap, report, err := retrieval.TraceMultiRoot(ctx, captureSnapshot(deps.Workspace), root.Repo, c.Selector, c.Intent, c.Clients)
	if err != nil {
		return err
	}
	if root.Format == "text" {
		return writeTraceFirstRead(deps.Out, report.FirstRead(snap.Status))
	}
	return emit(kctx, root, deps, snap, report)
}

func writeTraceFirstRead(out io.Writer, read retrieval.TraceFirstRead) error {
	var buf strings.Builder
	if rec := read.TestRecommendation; rec != nil {
		if rec.Test == nil {
			fmt.Fprintf(&buf, "Test recommendation: %s\n", rec.Reason)
		} else {
			label := "Recommended test"
			if rec.Kind == "smoke_test_candidate" {
				label = "Smoke-test candidate"
			}
			fmt.Fprintf(&buf, "%s: %s  %s (%s)\n", label, traceTerminalText(rec.Test.Symbol.Name), traceSourceLink(rec.Test.Root, *rec.Evidence), traceTerminalText(rec.Reason))
			if rec.Command != "" {
				fmt.Fprintf(&buf, "  From %s\n  %s\n", traceTerminalText(rec.WorkingDirectory), traceTerminalText(rec.Command))
			}
		}
	}
	fmt.Fprintf(&buf, "%s  %s\n", traceTerminalText(read.Target.Name), traceSourceLink(read.Root, read.Target.Location))
	writeEntry := func(label string, entry *retrieval.TraceEntry) {
		if entry == nil {
			fmt.Fprintf(&buf, "%s: no supported match in inspected source\n", label)
			return
		}
		fmt.Fprintf(&buf, "%s: %s  %s\n", label, traceTerminalText(entry.Symbol.Name), traceSourceLink(entry.Root, entry.Path[0].Site))
	}
	writeEntry("First caller", read.Caller)
	testLabel := "First test"
	if read.Test != nil {
		if read.Test.Kind == "direct_test" {
			testLabel += " (direct)"
		} else {
			testLabel += " (linked)"
		}
	}
	writeEntry(testLabel, read.Test)
	if read.Service != nil {
		hop := read.Service.Hops[0]
		fmt.Fprintf(&buf, "HTTP candidate: %s %s  %s\n", read.Service.Method, traceTerminalText(read.Service.Path), traceSourceLink(hop.Root, hop.Site))
	}
	if len(read.Limits) > 0 {
		fmt.Fprintf(&buf, "Coverage: %s\n", traceTerminalText(strings.Join(read.Limits, "; ")))
	}
	for _, root := range read.UnavailableRoots {
		fmt.Fprintf(&buf, "Unavailable client: %s\n", traceTerminalText(root))
	}
	_, err := io.WriteString(out, buf.String())
	return err
}

func traceSourceLink(root string, site analyze.Location) string {
	return fmt.Sprintf("%s:%d:%d", traceTerminalText(filepath.Join(root, filepath.FromSlash(site.Path))), site.Line, max(1, site.Column))
}

func traceTerminalText(value string) string {
	if strings.ContainsFunc(value, unicode.IsControl) {
		return strconv.QuoteToGraphic(value)
	}
	return value
}
