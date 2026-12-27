package cli

import (
	"context"

	"github.com/alecthomas/kong"
	"github.com/dotcommander/pan/internal/review"
)

// ReviewImpactCmd reports downstream evidence for one proposed Go interface change.
type ReviewImpactCmd struct {
	Base      string   `name:"base" required:"" help:"Local Git base commit or ref."`
	Interface string   `name:"interface" required:"" help:"Provider-relative package directory and exported interface, for example ./storage.Store."`
	Consumers []string `name:"consumer" required:"" sep:"none" help:"Explicit consumer checkout root. Repeat for each checkout."`
}

func (c ReviewImpactCmd) Run(kctx *kong.Context, root *Root, deps Deps, ctx context.Context) error {
	snapshot, result, err := review.ReviewInterfaceImpact(ctx, deps.Workspace, root.Repo, c.Base, c.Interface, c.Consumers)
	if err != nil {
		return err
	}
	return emit(kctx, root, deps, snapshot, result)
}
