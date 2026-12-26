package cli

import (
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/dotcommander/pan/internal/analyze"
	"github.com/dotcommander/pan/internal/app"
	"github.com/dotcommander/pan/internal/retrieval"
	"github.com/dotcommander/pan/internal/review"
	"github.com/dotcommander/pan/internal/scan"
)

func writeReviewBrief(w io.Writer, snap analyze.Snapshot, result map[string]any) error {
	s := styleFor(w)
	var b strings.Builder
	fmt.Fprintf(&b, "\n  %s  %s\n\n", s.paint(ansiBold+ansiCyan, "REVIEW BRIEF"), s.paint(ansiBold, filepath.Base(snap.Root)))
	if ov, ok := result["overview"].(scan.OverviewReport); ok {
		fmt.Fprintf(&b, "  %d files · %d symbols · %d edges\n", ov.Files, ov.Symbols, ov.Edges)
		fmt.Fprintf(&b, "  %d tests · %d generated · %d Go packages\n\n", ov.TestFiles, ov.GeneratedFiles, len(ov.GoPackages))
	}
	b.WriteString(s.paint(ansiBold, "  READ QUEUE") + "\n")
	if queue, ok := result["read_queue"].([]review.ReadItem); ok && len(queue) > 0 {
		for _, item := range queue {
			fmt.Fprintf(&b, "  %2d  %s\n", item.Rank, s.paint(ansiBold+ansiViolet, item.Path))
			meta := fmt.Sprintf("      %s · score %d", item.Lane, item.Score)
			if len(item.Why) > 0 {
				meta += " · " + strings.Join(item.Why, ", ")
			}
			fmt.Fprintf(&b, "%s\n", s.paint(ansiDim, meta))
		}
	} else {
		b.WriteString("  (empty read queue)\n")
	}
	if hygiene, ok := result["workspace_hygiene"].(app.ReviewBriefHygiene); ok {
		b.WriteString("\n" + s.paint(ansiBold, "  HYGIENE") + "\n")
		fmt.Fprintf(&b, "  tracked %d · untracked %d · ignored source %d\n", hygiene.Counts.Tracked, hygiene.Counts.Untracked, hygiene.Counts.IgnoredSource)
		if len(hygiene.UntrackedCode) > 0 {
			shown := hygiene.UntrackedCode[:min(5, len(hygiene.UntrackedCode))]
			fmt.Fprintf(&b, "  untracked code: %s\n", strings.Join(shown, ", "))
		}
		if hygiene.Note != "" {
			fmt.Fprintf(&b, "  %s\n", s.paint(ansiDim, hygiene.Note))
		}
	}
	if history, ok := result["history"].(scan.AuditHistoryReport); ok {
		fmt.Fprintf(&b, "\n  %s  %d hotspots · %d couplings\n", s.paint(ansiBold, "HISTORY"), len(history.Hotspots), len(history.Couplings))
	}
	if refactors, ok := result["refactor_signatures"].(scan.RefactorReport); ok {
		fmt.Fprintf(&b, "  %s  %d duplicate groups\n", s.paint(ansiBold, "SIGNATURES"), len(refactors.Groups))
	}
	if gates, ok := result["review_gates"].([]string); ok && len(gates) > 0 {
		b.WriteString("\n" + s.paint(ansiBold, "  GATES") + "\n")
		fmt.Fprintf(&b, "  %s\n", strings.Join(gates, " · "))
	}
	fmt.Fprintf(&b, "\n  %s\n", s.paint(ansiDim, analysisSummary(snap)))
	b.WriteString("  → pan scan risks\n")
	_, err := io.WriteString(w, b.String())
	return err
}

func writeFindMatches(w io.Writer, snap analyze.Snapshot, query string, matches []retrieval.SymbolMatch) error {
	s := styleFor(w)
	nameCounts := make(map[string]int, len(matches))
	for _, m := range matches {
		nameCounts[m.Symbol.Name]++
	}
	var b strings.Builder
	fmt.Fprintf(&b, "\n  %s  %s (%d)\n\n", s.paint(ansiBold+ansiCyan, "SYMBOL MATCHES"), query, len(matches))
	for _, m := range matches {
		fmt.Fprintf(&b, "  %-26s %-10s %s:%d  %s\n",
			s.paint(ansiBold, m.Symbol.Name),
			m.Symbol.Kind,
			m.File,
			m.Symbol.Location.Line,
			s.paint(ansiDim, m.Basis),
		)
		if nameCounts[m.Symbol.Name] > 1 && m.Handle != "" {
			fmt.Fprintf(&b, "    %s\n", s.paint(ansiDim, m.Handle))
		}
	}
	fmt.Fprintf(&b, "\n  %s\n", s.paint(ansiDim, analysisSummary(snap)))
	nextTarget := matches[0].Symbol.Name
	if nameCounts[nextTarget] > 1 && matches[0].Handle != "" {
		nextTarget = matches[0].Handle
	}
	fmt.Fprintf(&b, "  → pan context symbol %s\n", nextTarget)
	_, err := io.WriteString(w, b.String())
	return err
}

func writeCallEdges(w io.Writer, snap analyze.Snapshot, heading, selector string, edges []analyze.Edge) error {
	s := styleFor(w)
	var b strings.Builder
	fmt.Fprintf(&b, "\n  %s  %s (%d)\n\n", s.paint(ansiBold+ansiCyan, heading), selector, len(edges))
	if len(edges) == 0 {
		b.WriteString("  No matching edges in analyzed graph.\n")
		for _, diag := range snap.Diagnostics {
			if diag.Message != "" {
				fmt.Fprintf(&b, "  %s\n", s.paint(ansiDim, diag.Message))
			}
		}
	} else {
		for _, edge := range edges {
			fmt.Fprintf(&b, "  %s → %s  %s:%d  %s\n",
				s.paint(ansiBold, edge.From),
				edge.To,
				edge.Location.Path,
				edge.Location.Line,
				s.paint(ansiDim, "["+edge.Confidence+"]"),
			)
		}
	}
	fmt.Fprintf(&b, "\n  %s\n", s.paint(ansiDim, analysisSummary(snap)))
	_, err := io.WriteString(w, b.String())
	return err
}

func writeHygiene(w io.Writer, snap analyze.Snapshot, report scan.HygieneReport) error {
	s := styleFor(w)
	var b strings.Builder
	fmt.Fprintf(&b, "\n  %s  %s\n\n", s.paint(ansiBold+ansiCyan, "WORKSPACE HYGIENE"), filepath.Base(snap.Root))
	fmt.Fprintf(&b, "  tracked %d (source %d)\n", report.Counts.Tracked, report.Counts.TrackedSource)
	fmt.Fprintf(&b, "  untracked %d (code %d)\n", report.Counts.Untracked, report.Counts.UntrackedCode)
	fmt.Fprintf(&b, "  ignored %d (source %d)\n", report.Counts.Ignored, report.Counts.IgnoredSource)
	if len(report.Issues) > 0 {
		b.WriteString("\n" + s.paint(ansiBold, "  ISSUES") + "\n")
		for _, issue := range report.Issues {
			color := ansiAmber
			if issue.Severity == "high" {
				color = ansiRed
			}
			fmt.Fprintf(&b, "  %s  %s  %s\n", s.paint(color, issue.Severity), issue.ID, issue.Path)
		}
	}
	if report.Note != "" {
		fmt.Fprintf(&b, "\n  %s\n", s.paint(ansiDim, report.Note))
	}
	fmt.Fprintf(&b, "\n  %s\n", s.paint(ansiDim, analysisSummary(snap)))
	_, err := io.WriteString(w, b.String())
	return err
}

func writeChanges(w io.Writer, snap analyze.Snapshot, report scan.ChangesReport) error {
	s := styleFor(w)
	var b strings.Builder
	fmt.Fprintf(&b, "\n  %s  last %d days\n\n", s.paint(ansiBold+ansiCyan, "RECENT CHANGES"), report.Days)
	if !report.GitAvailable {
		note := report.Note
		if note == "" {
			note = "git history unavailable"
		}
		fmt.Fprintf(&b, "  %s\n", s.paint(ansiAmber, note))
		_, err := io.WriteString(w, b.String())
		return err
	}
	fmt.Fprintf(&b, "  %d commits · %d fix commits · %d files touched\n", report.Commits, report.FixCommits, report.FilesTouched)
	if len(report.TopFiles) > 0 {
		b.WriteString("\n" + s.paint(ansiBold, "  TOP CHURN") + "\n")
		for _, file := range report.TopFiles {
			suffix := ""
			if file.FixTouches > 0 {
				suffix = fmt.Sprintf(" · %d fix", file.FixTouches)
			}
			fmt.Fprintf(&b, "  %3d  %s%s\n", file.Commits, file.Path, s.paint(ansiDim, suffix))
		}
	}
	if report.Note != "" {
		fmt.Fprintf(&b, "\n  %s\n", s.paint(ansiDim, report.Note))
	}
	fmt.Fprintf(&b, "\n  %s\n", s.paint(ansiDim, analysisSummary(snap)))
	_, err := io.WriteString(w, b.String())
	return err
}
