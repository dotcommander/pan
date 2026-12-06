package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/dotcommander/pan/internal/pipeline/impact"
	"github.com/dotcommander/pan/internal/pipeline/scan"
	"github.com/dotcommander/pan/internal/pipeline/spec"
	"github.com/dotcommander/pan/internal/ranking"
)

// ImpactResult holds a resolved spec and its blast-radius analysis.
type ImpactResult struct {
	SpecPath   string
	SourceRoot string
	Analysis   *impact.Result
}

// PipelineImpact resolves or derives a spec, then analyzes the target's blast radius.
func (s Service) PipelineImpact(ctx context.Context, target, specArg, repoRoot string) (ImpactResult, error) {
	loaded, resolvedSpecPath, loadErr := s.impactSpec(specArg, repoRoot)
	if loadErr != nil {
		return ImpactResult{}, loadErr
	}
	sourceRoot := repoRoot
	if sourceRoot == "" {
		sourceRoot = "."
	}
	if loaded != nil {
		sourceRoot = spec.ProjectRootForSpec(loaded, resolvedSpecPath, repoRoot)
		if specArg == "" && repoRoot != "" {
			if err := ensureContainedRoot(repoRoot, sourceRoot); err != nil {
				return ImpactResult{}, err
			}
		}
	}
	index := ranking.NewGo(sourceRoot, ranking.GoConfig{})
	if err := index.Build(ctx); err != nil {
		return ImpactResult{}, fmt.Errorf("capture impact source: %w", err)
	}
	if loaded == nil {
		var err error
		loaded, err = scan.ScanIndex(ctx, index, scan.Config{})
		if err != nil {
			return ImpactResult{}, fmt.Errorf("scan repository for impact: %w", err)
		}
		sourceRoot = index.Source().Root
		loaded.Root = sourceRoot
	}
	analysis, err := impact.Analyze(ctx, loaded, sourceRoot, target, index.Ranked(), index.Source())
	if err != nil {
		return ImpactResult{}, fmt.Errorf("impact analysis: %w", err)
	}
	return ImpactResult{SpecPath: resolvedSpecPath, SourceRoot: sourceRoot, Analysis: analysis}, nil
}

func (s Service) impactSpec(specArg, repoRoot string) (*spec.Spec, string, error) {
	if specArg != "" {
		loaded, path, err := loadPipelineSpec(specArg)
		if err != nil {
			return nil, "", err
		}
		return loaded, path, nil
	}
	root := repoRoot
	if root == "" {
		root = "."
	}
	candidate := filepath.Join(root, "pan.yaml")
	if _, err := os.Stat(candidate); err == nil {
		loaded, path, loadErr := loadPipelineSpec(candidate)
		return loaded, path, loadErr
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, "", fmt.Errorf("inspect impact spec %s: %w", candidate, err)
	}
	if specArg == "" {
		cached, err := spec.SafeScanOutputPath(spec.ProjectName(root))
		if err != nil {
			return nil, "", fmt.Errorf("resolve impact spec path: %w", err)
		}
		if _, statErr := os.Stat(cached); statErr == nil {
			loaded, path, loadErr := loadPipelineSpec(cached)
			return loaded, path, loadErr
		} else if !errors.Is(statErr, os.ErrNotExist) {
			return nil, "", fmt.Errorf("inspect impact spec %s: %w", cached, statErr)
		}
	}
	return nil, candidate, nil
}

func ensureContainedRoot(repoRoot, sourceRoot string) error {
	absRepo, err := filepath.Abs(repoRoot)
	if err != nil {
		return fmt.Errorf("resolve repository root: %w", err)
	}
	absSource, err := filepath.Abs(sourceRoot)
	if err != nil {
		return fmt.Errorf("resolve spec root: %w", err)
	}
	if resolved, err := filepath.EvalSymlinks(absRepo); err == nil {
		absRepo = resolved
	}
	if resolved, err := filepath.EvalSymlinks(absSource); err == nil {
		absSource = resolved
	}
	rel, err := filepath.Rel(absRepo, absSource)
	if err != nil || rel == ".." || (len(rel) >= 3 && rel[:3] == ".."+string(filepath.Separator)) {
		return fmt.Errorf("auto-discovered pan.yaml root %q escapes repository %q", sourceRoot, repoRoot)
	}
	return nil
}
