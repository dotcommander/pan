package app

import (
	"context"
	"fmt"
	"path/filepath"
	"time"

	"github.com/dotcommander/pan/internal/pipeline/scan"
	"github.com/dotcommander/pan/internal/pipeline/spec"
	"github.com/dotcommander/pan/internal/pipeline/storyboard"
	"github.com/dotcommander/pan/internal/ranking"
)

// StoryboardOptions controls optional storyboard enrichments.
type StoryboardOptions struct {
	MaxPhases, MaxStages int
	Review, Compare      string
	CommandHelp          string
	RefreshSpec          bool
	RefreshAfter         time.Duration
}

// StoryboardResult carries the storyboard and command-help provenance.
type StoryboardResult struct {
	Storyboard     storyboard.Storyboard
	Root           string
	RefreshPath    string
	HelpProvenance string
	Source         *ranking.GoSource `json:"-"`
}

// PipelineStoryboard scans root and adds only explicitly requested live
// enrichments. Command execution occurs only with CommandHelp set to execute.
func (s Service) PipelineStoryboard(ctx context.Context, root string, opts StoryboardOptions) (StoryboardResult, error) {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return StoryboardResult{}, fmt.Errorf("resolve root: %w", err)
	}
	result := StoryboardResult{Root: absRoot}
	index := ranking.NewGo(absRoot, ranking.GoConfig{})
	scanned, err := scan.ScanIndex(ctx, index, scan.Config{MaxPhases: opts.MaxPhases, MaxStages: opts.MaxStages})
	if err != nil {
		return result, err
	}
	result.Source = index.Source()
	if opts.RefreshSpec {
		refresh, refreshErr := storyboard.RefreshStaleSpec(absRoot, spec.ProjectNameFrom(absRoot, index.Source().ReadFile), scanned, opts.RefreshAfter)
		if refreshErr == nil {
			result.RefreshPath = refresh.Path
		}
	}
	sb := storyboard.Build(scanned, index.Source(), "")
	commands, provenance, helpErr := storyboard.ResolveCommandHelpWithOptions(ctx, opts.CommandHelp, absRoot, s.deps.Config.CommandHelp)
	result.HelpProvenance = provenance
	sb.Commands, sb.CommandHelp = commands, provenance
	result.Storyboard = sb
	if helpErr != nil {
		return result, helpErr
	}
	compare := opts.Compare
	if compare == "" {
		compare = result.RefreshPath
	}
	if compare != "" {
		path, resolveErr := spec.Resolve(compare)
		if resolveErr != nil {
			return result, resolveErr
		}
		storyboard.EnrichDiff(&sb, scanned, path)
	}
	if opts.Review != "" {
		path, resolveErr := spec.Resolve(opts.Review)
		if resolveErr != nil {
			return result, resolveErr
		}
		storyboard.EnrichReview(ctx, &sb, absRoot, index, path)
	}
	storyboard.EnrichCommandDrift(&sb)
	result.Storyboard, result.HelpProvenance = sb, provenance
	return result, nil
}
