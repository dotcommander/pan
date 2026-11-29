package retrieval

import (
	"slices"

	"github.com/dotcommander/pan/internal/analyze"
)

// TraceFirstRead is a small projection for interactive use.
type TraceFirstRead struct {
	TestRecommendation *TraceTestRecommendation `json:"test_recommendation,omitempty"`
	Root               string                   `json:"root"`
	Target             analyze.Symbol           `json:"target"`
	Caller             *TraceEntry              `json:"caller,omitempty"`
	Test               *TraceEntry              `json:"test,omitempty"`
	Service            *TraceServicePath        `json:"service,omitempty"`
	Complete           bool                     `json:"complete"`
	Limits             []string                 `json:"limits,omitempty"`
	UnavailableRoots   []string                 `json:"unavailable_roots,omitempty"`
}

func (report TraceReport) FirstRead(status analyze.Status) TraceFirstRead {
	result := TraceFirstRead{TestRecommendation: report.TestRecommendation, Root: report.TargetRoot, Target: report.Target, Complete: status.Complete, Limits: slices.Clone(status.Limits)}
	if len(report.Callers) > 0 {
		result.Caller = &report.Callers[0]
	}
	if len(report.Tests) > 0 {
		result.Test = &report.Tests[0]
	}
	if len(report.Services) > 0 {
		result.Service = &report.Services[0]
	}
	for _, coverage := range report.Coverage {
		if coverage.State == "unavailable" {
			result.UnavailableRoots = append(result.UnavailableRoots, coverage.Root)
		}
	}
	if len(report.UnresolvedJoins) > 0 {
		result.Limits = append(result.Limits, report.UnresolvedJoins[0].Reason)
	}
	if len(report.Gaps) > 0 {
		result.Limits = append(result.Limits, report.Gaps[0].Reason)
	}
	return result
}
