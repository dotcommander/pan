package app

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/dotcommander/pan/internal/analyze"
	"github.com/dotcommander/pan/internal/ranking"
	"github.com/dotcommander/pan/internal/repo"
	"github.com/dotcommander/pan/internal/retrieval"
	"github.com/dotcommander/pan/internal/scan"
)

// FileImpact builds the evidence-backed impact packet for one source file.
func (s Service) FileImpact(ctx context.Context, root, file string) (analyze.Snapshot, retrieval.ImpactResult, error) {
	snap, ranked, err := s.ranked(ctx, root, ranking.Options{})
	if err != nil {
		return analyze.Snapshot{}, retrieval.ImpactResult{}, err
	}
	rel, err := impactRelativePath(snap.Root, file)
	if err != nil {
		return snap, retrieval.ImpactResult{}, err
	}
	result, ok := retrieval.Impact(ranked, rel)
	if !ok {
		return snap, retrieval.ImpactResult{}, fmt.Errorf("file %q not found in analyzed snapshot", rel)
	}
	effects, err := scan.Effects(ctx, snap, 0)
	if err != nil {
		return snap, retrieval.ImpactResult{}, err
	}
	result.Boundaries = scan.EffectBoundaries(effects, rel)
	return snap, result, nil
}

func impactRelativePath(root, file string) (string, error) {
	if strings.TrimSpace(file) == "" {
		return "", errors.New("file is required")
	}
	rel, err := repo.RelativePath(root, file)
	if err != nil || rel == "." {
		return "", fmt.Errorf("file %q is outside repository root", file)
	}
	return rel, nil
}
