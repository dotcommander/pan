package app

import (
	"context"
	"time"

	"github.com/dotcommander/pan/internal/analyze"
	"github.com/dotcommander/pan/internal/review"
	"github.com/dotcommander/pan/internal/scan"
)

// composeReview derives the deterministic audit report from one finalized
// snapshot. It is shared by one-shot report commands and long-lived agent
// serve sessions so both answer from identical evidence.
func composeReview(ctx context.Context, snap analyze.Snapshot, top int) (review.Report, error) {
	sources, err := scan.ReviewSources(ctx, snap, scan.ReviewSourceOptions{})
	if err != nil {
		return review.Report{}, err
	}
	paths, err := review.ReportPaths(snap)
	if err != nil {
		return review.Report{}, err
	}
	hygiene := scan.Hygiene(ctx, snap.Root, snap)
	changes := scan.ChangesForSnapshot(ctx, snap.Root, snap, defaultReviewChangeDays, 0, time.Time{})
	return review.Compose(review.Packets{Root: snap.Root, Overview: scan.Overview(snap), Risks: sources.Risks, Surface: sources.Surface, Effects: sources.Effects, Hygiene: hygiene, Changes: changes, Paths: paths}, top), nil
}
