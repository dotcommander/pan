package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/alecthomas/kong"
	"github.com/dotcommander/pan/internal/codemap"
	"github.com/dotcommander/pan/internal/codemap/htmlmap"
	"github.com/dotcommander/pan/internal/pipeline/atomicfile"
	"github.com/dotcommander/pan/internal/render"
)

// runHTML publishes a fully rendered map only after the snapshot and artifact
// have been produced successfully. Raw mode never emits envelope metadata.
func (c ContextMapCmd) runHTML(kctx *kong.Context, root *Root, deps Deps, ctx context.Context, opts codemap.Options) error {
	snap, artifact, err := deps.App.MapArtifact(ctx, root.Repo, opts)
	if err != nil {
		return err
	}
	body, err := htmlmap.Render(render.NewEnvelope(commandPath(kctx), snap.Root, snap.Status, artifact, snap.Diagnostics))
	if err != nil {
		return fmt.Errorf("render HTML map: %w", err)
	}
	if c.Output == "-" {
		_, err := deps.Out.Write(body)
		return err
	}
	if info, err := os.Stat(filepath.Dir(c.Output)); err != nil {
		return fmt.Errorf("write %s: %w", c.Output, err)
	} else if !info.IsDir() {
		return fmt.Errorf("write %s: parent is not a directory", c.Output)
	}
	if err := atomicfile.Write(c.Output, body, 0o644); err != nil {
		return fmt.Errorf("write %s: %w", c.Output, err)
	}
	if c.Open {
		path, err := filepath.Abs(c.Output)
		if err != nil {
			return fmt.Errorf("resolve output: %w", err)
		}
		openBrowser(path)
	}
	return emit(kctx, root, deps, snap, map[string]any{outputKey: c.Output, formatKey: "html"})
}
