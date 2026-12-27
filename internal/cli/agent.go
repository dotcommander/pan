package cli

import (
	"bufio"
	"context"

	"github.com/alecthomas/kong"
	"github.com/dotcommander/pan/internal/agent"
)

// AgentCmd serves the NDJSON JSON-RPC 2.0 protocol over stdio.
type AgentCmd struct {
	Serve AgentServeCmd `cmd:"" default:"withargs" help:"JSON-RPC 2.0 NDJSON service over stdio."`
}

// AgentServeCmd is `pan agent [serve]`.
type AgentServeCmd struct {
	Clients  []string `name:"client" sep:"none" help:"Explicit JS/TS root for review/trace. Repeat for each checkout."`
	Outcomes string   `name:"outcomes" type:"path" help:"Optional local eval outcome ledger; enables review/feedback writes."`
}

// Run executes `pan agent [serve]`.
func (c AgentServeCmd) Run(_ *kong.Context, root *Root, deps Deps, ctx context.Context) error {
	var (
		outcomes agent.OutcomeWriter
		err      error
	)
	if c.Outcomes != "" {
		outcomes, err = agent.OpenOutcomeLedger(c.Outcomes)
		if err != nil {
			return err
		}
	}
	state := agent.NewSession(deps.Workspace, root.Repo, c.Clients...)
	return agent.RunServeWithOptions(ctx, bufio.NewReader(deps.In), deps.Out, state, outcomes, 0)
}
