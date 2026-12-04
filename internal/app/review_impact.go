package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"

	"github.com/dotcommander/pan/internal/analyze"
	"github.com/dotcommander/pan/internal/repo"
	"github.com/dotcommander/pan/internal/review"
)

const MaxImpactConsumers = 8
const maxImpactSites = 100

type ImpactCoverage struct {
	Root     string         `json:"root"`
	State    string         `json:"state"`
	Analysis analyze.Status `json:"analysis"`
	Limits   []string       `json:"limits,omitempty"`
}

type RootImpactSite struct {
	Root string `json:"root"`
	review.ImpactSite
}

type ChangeImpactReport struct {
	Change      review.InterfaceChange `json:"change"`
	Coverage    []ImpactCoverage       `json:"coverage"`
	Findings    []RootImpactSite       `json:"findings"`
	Omitted     int                    `json:"omitted,omitempty"`
	Summary     string                 `json:"summary"`
	ScopeLimits []string               `json:"scope_limits"`
}

// ReviewChangeImpact inspects independent bounded live captures for one proposed change.
func (s Service) ReviewChangeImpact(ctx context.Context, provider, base, selector string, consumers []string) (analyze.Snapshot, ChangeImpactReport, error) {
	var report ChangeImpactReport
	if len(consumers) == 0 || len(consumers) > MaxImpactConsumers {
		return analyze.Snapshot{}, report, fmt.Errorf("select 1 to %d consumer roots", MaxImpactConsumers)
	}
	root, err := filepath.EvalSymlinks(provider)
	if err != nil {
		return analyze.Snapshot{}, report, fmt.Errorf("resolve provider: %w", err)
	}
	root, err = filepath.Abs(root)
	if err != nil {
		return analyze.Snapshot{}, report, err
	}
	s.deps.SnapshotSource = liveSnapshotSource
	providerSnap, err := s.Snapshot(ctx, root)
	if err != nil {
		return providerSnap, report, err
	}
	change, err := review.CompareInterface(ctx, providerSnap, base, selector)
	if err != nil {
		return providerSnap, report, err
	}
	change.ProviderRoot = root
	report.Change = change
	report.ScopeLimits = []string{"implicit interface satisfaction and runtime build selection are outside supported source evidence", "impact assumes the selected consumers adopt the provider change"}
	report.Coverage = []ImpactCoverage{}
	report.Findings = []RootImpactSite{}
	if len(change.Limits) != 0 {
		providerSnap.Status.Complete = false
		providerSnap.Status.Limits = append(providerSnap.Status.Limits, change.Limits...)
	}

	roots := make(map[string]error)
	for _, consumer := range consumers {
		absolute, absErr := filepath.Abs(consumer)
		if absErr != nil {
			return providerSnap, report, absErr
		}
		resolved, resolveErr := filepath.EvalSymlinks(absolute)
		if resolveErr == nil {
			absolute = resolved
			if absolute == root {
				return providerSnap, report, fmt.Errorf("consumer must differ from provider: %s", absolute)
			}
			info, statErr := os.Stat(absolute)
			if statErr != nil {
				resolveErr = statErr
			} else if !info.IsDir() {
				resolveErr = fmt.Errorf("consumer root is not a directory")
			}
		}
		roots[absolute] = resolveErr
	}
	ordered := make([]string, 0, len(roots))
	for name := range roots {
		ordered = append(ordered, name)
	}
	slices.Sort(ordered)

	captures := make(map[string]analyze.Snapshot)
	duplicateProvider := false
	for _, name := range ordered {
		if err := ctx.Err(); err != nil {
			return providerSnap, report, err
		}
		coverage := ImpactCoverage{Root: name, State: "unavailable"}
		readErr := roots[name]
		if readErr == nil {
			var snap analyze.Snapshot
			snap, readErr = s.Snapshot(ctx, name)
			if readErr == nil {
				captures[name] = snap
				coverage.State = "inspected"
				coverage.Analysis = snap.Status
				if !snap.Status.Complete {
					coverage.State = "partial"
				}
				for _, skip := range snap.Status.Skipped {
					// Metadata directories do not reduce Go source coverage.
					if skip != ".git (excluded)" {
						coverage.State = "partial"
					}
				}
				duplicateProvider = duplicateProvider || repo.ModulePathBytes(snap.Captured["go.mod"]) == change.Module
			}
		}
		if readErr != nil {
			coverage.Limits = []string{readErr.Error()}
		}
		report.Coverage = append(report.Coverage, coverage)
	}
	for i := range report.Coverage {
		if err := ctx.Err(); err != nil {
			return providerSnap, report, err
		}
		coverage := &report.Coverage[i]
		snap, ok := captures[coverage.Root]
		if !ok {
			continue
		}
		if duplicateProvider {
			coverage.State = "partial"
			coverage.Limits = append(coverage.Limits, "multiple selected roots declare the provider module")
			continue
		}
		sites, limits, err := review.InspectImpact(ctx, snap, change)
		if err != nil {
			return providerSnap, report, err
		}
		coverage.Limits = append(coverage.Limits, limits...)
		if len(limits) != 0 {
			coverage.State = "partial"
		}
		for _, site := range sites {
			report.Findings = append(report.Findings, RootImpactSite{Root: coverage.Root, ImpactSite: site})
		}
	}
	sort.Slice(report.Findings, func(i, j int) bool {
		a, b := report.Findings[i], report.Findings[j]
		if a.Method != b.Method {
			return a.Method < b.Method
		}
		if a.Root != b.Root {
			return a.Root < b.Root
		}
		if a.Location.Path != b.Location.Path {
			return a.Location.Path < b.Location.Path
		}
		if a.Location.Line != b.Location.Line {
			return a.Location.Line < b.Location.Line
		}
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		return a.Location.Column < b.Location.Column
	})
	report.Findings = slices.CompactFunc(report.Findings, func(a, b RootImpactSite) bool { return a == b })
	if len(report.Findings) > maxImpactSites {
		report.Omitted = len(report.Findings) - maxImpactSites
		report.Findings = report.Findings[:maxImpactSites]
		providerSnap.Status.Complete = false
		providerSnap.Status.Limits = append(providerSnap.Status.Limits, "impact findings truncated")
	}
	for _, coverage := range report.Coverage {
		if coverage.State != "inspected" {
			providerSnap.Status.Complete = false
			providerSnap.Status.Limits = append(providerSnap.Status.Limits, "incomplete consumer coverage")
			break
		}
	}
	report.Summary = "No supported matches in inspected source."
	if len(change.Methods) == 0 && len(change.Limits) == 0 {
		report.Summary = "No supported method changes."
	} else if len(report.Findings) != 0 {
		report.Summary = fmt.Sprintf("%d downstream findings in inspected source.", len(report.Findings))
	}
	return providerSnap, report, ctx.Err()
}
