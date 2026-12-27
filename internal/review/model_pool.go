package review

import (
	"context"
	"regexp"
	"strings"
	"sync"

	"github.com/dotcommander/pan/internal/config"
	"github.com/dotcommander/pan/internal/provider"
)

const (
	modelBatchSize        = 8
	modelScoreConcurrency = 4
)

var outputSecretPatterns = []struct {
	pattern     *regexp.Regexp
	replacement string
}{
	{
		pattern:     regexp.MustCompile(`(?i)\b([a-z][a-z0-9+.-]*://)[^/?#@\s]+@`),
		replacement: `${1}`,
	},
	{
		pattern:     regexp.MustCompile(`(?i)(\bBearer[ \t]+)[A-Za-z0-9._~+/=-]{12,}(["',;)\]}]|$)`),
		replacement: `${1}[redacted]${2}`,
	},
	{
		pattern:     regexp.MustCompile(`\beyJ[A-Za-z0-9_-]+\.eyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]{4,}\b`),
		replacement: `[redacted]`,
	},
	{
		pattern:     regexp.MustCompile(`\bwhsig_[A-Za-z0-9._~+/=-]{12,}`),
		replacement: `[redacted]`,
	},
	{
		pattern:     regexp.MustCompile(`\b(?:ghp|gho|ghu|ghs|ghr)_[A-Za-z0-9_]{36,}\b|\bgithub_pat_[A-Za-z0-9_]{20,}_[A-Za-z0-9_]{20,}\b|\bsk-[A-Za-z0-9]{20,}\b|\bxox[baprs]-[A-Za-z0-9-]{20,}\b|\bAKIA[0-9A-Z]{16}\b`),
		replacement: `[redacted]`,
	},
	{
		pattern:     regexp.MustCompile(`(?i)(\b(?:authorization|proxy-authorization)\b["']?[ \t]*(?::|=)[ \t]*["']?(?:[A-Za-z][A-Za-z0-9_-]*[ \t]+)?)([A-Za-z0-9][A-Za-z0-9._~+/=-]{7,})`),
		replacement: `${1}[redacted]`,
	},
	{
		pattern:     regexp.MustCompile(`(?i)(\b(?:api[_-]?key|access[_-]?token|auth[_-]?token|token|secret|password|passwd|credential)\b["']?[ \t]*(?::|=)[ \t]*["']?)([A-Za-z0-9][A-Za-z0-9._~+/=-]{7,})`),
		replacement: `${1}[redacted]`,
	},
}

// ScrubSecrets redacts credential-like literals from text before caching or
// emitting model summaries, reasons, or sliced context components.
func ScrubSecrets(text string) string {
	for _, entry := range outputSecretPatterns {
		text = entry.pattern.ReplaceAllString(text, entry.replacement)
	}
	return text
}

func scrubSlice(items []string) []string {
	if len(items) == 0 {
		return nil
	}
	out := make([]string, len(items))
	for i, item := range items {
		out[i] = ScrubSecrets(item)
	}
	return out
}

// modelScoreLimit bounds how many pre-ranked kept rows receive a model call.
// When top > 0, it extends past top by a margin (half of top, at least 25) and
// enforces a minimum floor of 24 (capped at keptLen).
func modelScoreLimit(top, keptLen int) int {
	if top <= 0 || keptLen == 0 {
		return keptLen
	}
	margin := max(top/2, 25)
	return min(keptLen, max(top+margin, 24))
}

type missCandidate struct {
	keptIdx int
	key     string
	row     ReadItem
}

type batchVerdict struct {
	status  string // "success" | "inconclusive" | "error"
	score   int
	summary string
	reasons []string
	detail  string
}

// runScoreBatches partitions cache misses into batches of batchSize and scores
// them with up to workers concurrent goroutines. Each goroutine writes into a
// disjoint subslice of outcomes, so no lock is required.
func runScoreBatches(
	ctx context.Context,
	misses []missCandidate,
	batchSize, workers int,
	scoreFn func(context.Context, []ReadItem) ([]batchVerdict, error),
) ([]batchVerdict, error) {
	if len(misses) == 0 {
		return nil, ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if batchSize < 1 {
		batchSize = 1
	}
	if workers < 1 {
		workers = 1
	}
	numBatches := (len(misses) + batchSize - 1) / batchSize
	workers = min(workers, numBatches)

	outcomes := make([]batchVerdict, len(misses))
	sem := make(chan struct{}, workers)
	errCh := make(chan error, numBatches)
	var wg sync.WaitGroup

	for start := 0; start < len(misses); start += batchSize {
		end := min(start+batchSize, len(misses))
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
			wg.Wait()
			return nil, ctx.Err()
		}
		batchRows := make([]ReadItem, end-start)
		for i := start; i < end; i++ {
			batchRows[i-start] = misses[i].row
		}
		wg.Add(1)
		// Exit condition: scores one bounded batch, writes into disjoint
		// outcomes[start:end], releases semaphore slot, and returns before wg.Wait().
		go func(s, e int, rows []ReadItem) {
			defer wg.Done()
			defer func() { <-sem }()
			results, err := scoreFn(ctx, rows)
			if err != nil {
				errCh <- err
				return
			}
			copy(outcomes[s:e], results)
		}(start, end, batchRows)
	}
	wg.Wait()
	close(errCh)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	for err := range errCh {
		return nil, err
	}
	return outcomes, nil
}

// scoreBatch applies cache lookups and one provider batch call directly to
// rows, retaining compatibility with focused unit tests of single-batch behavior.
func (o ModelOptions) scoreBatch(ctx context.Context, client *provider.Client, rows []ReadItem, cache *modelScoreCache) error {
	missing := make([]int, 0, len(rows))
	for i := range rows {
		if cached, ok := loadModelScore(o, cache, rows[i]); ok {
			applyModelScore(&rows[i], cached)
			continue
		}
		missing = append(missing, i)
	}
	if len(missing) == 0 {
		return nil
	}
	requested := make([]ReadItem, len(missing))
	for local, i := range missing {
		requested[local] = rows[i]
	}
	prompt := o.Prompt
	if prompt == "" {
		prompt = config.Default().ReviewModelPrompt
	}
	outcomes, err := scoreProviderBatch(ctx, client, prompt, requested)
	if err != nil {
		return err
	}
	for local, i := range missing {
		outcome := outcomes[local]
		switch outcome.status {
		case "success":
			key := cacheKey(o, rows[i])
			cached := cachedModelScore{
				Score:   outcome.score,
				Summary: ScrubSecrets(strings.TrimSpace(outcome.summary)),
				Reasons: scrubSlice(cleanModelReasons(outcome.reasons)),
			}
			applyModelScore(&rows[i], cached)
			if o.ContentHashes == nil || o.ContentHashes[rows[i].Path] != "" {
				storeModelScore(o, cache, key, cached)
			}
		case "inconclusive":
			markModelInconclusive(&rows[i], outcome.detail)
		default:
			rows[i].ModelVerdict = &ModelVerdict{Status: "error", Detail: sanitizeModelDetail(outcome.detail)}
		}
	}
	return nil
}
