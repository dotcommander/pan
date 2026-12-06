package app

import (
	"context"
	"fmt"
	"strings"

	"github.com/dotcommander/pan/internal/analyze"
	"github.com/dotcommander/pan/internal/config"
	"github.com/dotcommander/pan/internal/scan"
)

// StructureWithOptions builds the restructure overview after the shared
// audit selectors. A non-nil override replaces the configured (or
// repo-local) structure policy wholesale, so CLI boundary flags win.
func (s Service) StructureWithOptions(ctx context.Context, root string, options AuditOptions, override *config.StructureRules) (analyze.Snapshot, scan.StructureReport, error) {
	if err := options.Validate(); err != nil {
		return analyze.Snapshot{}, scan.StructureReport{}, err
	}
	cfg := s.sourceAnalysisConfig(ctx, root)
	snap, err := s.buildSnapshot(ctx, root, cfg)
	if err != nil {
		return analyze.Snapshot{}, scan.StructureReport{}, err
	}
	filtered := filterAuditSnapshot(snap, options)
	rules := cfg.Structure
	if override != nil {
		if err := override.Validate(); err != nil {
			return analyze.Snapshot{}, scan.StructureReport{}, fmt.Errorf("structure override: %w", err)
		}
		rules = *override
	}
	report, err := scan.Structure(ctx, filtered, rules, options.Limit)
	return snap, report, err
}

// ParseBoundaryFlags converts repeatable "path=kind" flags into a structure
// policy. It returns nil when no flags are given so configuration and
// inference keep operating.
func ParseBoundaryFlags(flags []string) (*config.StructureRules, error) {
	if len(flags) == 0 {
		return nil, nil
	}
	rules := &config.StructureRules{}
	for _, flag := range flags {
		path, kind, ok := strings.Cut(flag, "=")
		if !ok || path == "" || kind == "" {
			return nil, fmt.Errorf("boundary %q: want path=kind", flag)
		}
		rules.Boundaries = append(rules.Boundaries, config.StructureBoundary{Path: path, Kind: kind})
	}
	if err := rules.Validate(); err != nil {
		return nil, err
	}
	return rules, nil
}
