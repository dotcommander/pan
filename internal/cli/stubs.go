package cli

import "path/filepath"

// displayRepo resolves the reported repository path without asserting that
// the target exists.
func displayRepo(repo string) string {
	if abs, err := filepath.Abs(repo); err == nil {
		return abs
	}
	return repo
}

// ReviewCmd groups structured audit packets and reports.
type ReviewCmd struct {
	HTTP    ReviewHTTPCmd    `cmd:"" help:"Review changed backend routes and affected calls across selected JS/TS roots."`
	Trace   ReviewTraceCmd   `cmd:"" help:"Trace callers, tests, and optional HTTP consumers before changing a Go function."`
	Impact  ReviewImpactCmd  `cmd:"" help:"Review downstream impact of a Go interface change."`
	Import  ReviewImportCmd  `cmd:"" help:"Import existing ast-grep, jscpd or SCIP evidence without running tools."`
	Brief   ReviewBriefCmd   `cmd:"" help:"Bounded audit first-read brief."`
	Report  ReviewReportCmd  `cmd:"" help:"Full audit report."`
	Risks   ReviewRisksCmd   `cmd:"" help:"Risk packets."`
	Effects ReviewEffectsCmd `cmd:"" help:"Effect packets."`
	Eval    ReviewEvalCmd    `cmd:"" help:"Evaluate an outcome ledger against report documents."`
	Receipt ReviewReceiptCmd `cmd:"" help:"Validate a host-agent execution receipt against a selection document."`
	Outputs ReviewOutputsCmd `cmd:"" help:"Report output inventory."`
}
