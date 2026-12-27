package review

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/dotcommander/pan/internal/config"
	"github.com/dotcommander/pan/internal/provider"
)

const (
	localModel       = "Qwen3.6-35B-A3B-oQ4-fp16-mtp"
	localBaseURL     = "http://127.0.0.1:8000/v1"
	localProfileEnv  = "PAN_API_KEY"
	modelCacheLimit  = 5000
	modelResponseCap = 1 << 20
)

// ModelOptions selects optional OpenAI-compatible or Jev typed-verdict report
// scoring. Empty Model and Jev=false keeps the report deterministic and offline.
type ModelOptions struct {
	Model         string
	BaseURL       string
	APIKeyEnv     string
	Local         bool
	Jev           bool
	JevConfig     config.JevRules
	Top           int
	NoCache       bool
	CacheDir      string
	ContentHashes map[string]string
	Prompt        string
}

type modelScore struct {
	Index   int      `json:"index"`
	Score   int      `json:"score"`
	Summary string   `json:"summary"`
	Reasons []string `json:"reasons"`
}

type cachedModelScore struct {
	Score    int
	Summary  string
	Reasons  []string
	CachedAt int64 `json:"cached_at,omitempty"`
}

// Resolve validates scoring options, rejects conflicting modes, and resolves
// defaults and cache location without writing user configuration.
func (o ModelOptions) Resolve() (ModelOptions, error) {
	if o.Local && o.Jev {
		return ModelOptions{}, errors.New("--local and --jev are mutually exclusive")
	}
	if o.Local {
		if o.Model == "" {
			o.Model = localModel
		}
		if o.BaseURL == "" {
			o.BaseURL = localBaseURL
		}
		if o.APIKeyEnv == "" {
			o.APIKeyEnv = localProfileEnv
		}
	}
	if o.Jev {
		o.JevConfig = o.JevConfig.Normalized()
		if o.Model == "" {
			o.Model = o.JevConfig.Model
		}
		if o.BaseURL == "" {
			o.BaseURL = o.JevConfig.BaseURL
		}
		if o.APIKeyEnv == "" {
			o.APIKeyEnv = o.JevConfig.APIKeyEnv
		}
		if o.BaseURL == "" {
			return ModelOptions{}, errors.New("jev scoring requires --base-url")
		}
		if o.Model == "" {
			return ModelOptions{}, errors.New("jev scoring requires --model")
		}
		return resolveModelCacheDir(o)
	}
	if o.Prompt == "" {
		o.Prompt = config.Default().ReviewModelPrompt
	}
	if o.Model == "" {
		return o, nil
	}
	if o.BaseURL == "" {
		return ModelOptions{}, errors.New("model scoring requires --base-url")
	}
	return resolveModelCacheDir(o)
}

// Score annotates only the deterministically retained kept queue (bounded by
// modelScoreLimit) using a 4-worker batch pool. Cache reads and writes stay
// single-threaded around the pool, and summaries/reasons are secret-scrubbed
// before caching or rendering.
func (o ModelOptions) Score(ctx context.Context, report Report) (Report, error) {
	o, err := o.Resolve()
	if err != nil || (!o.Jev && o.Model == "") || len(report.ReadQueue) == 0 {
		return report, err
	}
	report.ReadQueue = append([]ReadItem(nil), report.ReadQueue...)
	for i := range report.ReadQueue {
		report.ReadQueue[i].Why = append([]string(nil), report.ReadQueue[i].Why...)
	}
	kept := make([]ReadItem, 0, len(report.ReadQueue))
	for _, row := range report.ReadQueue {
		if row.Lane == LaneKept {
			kept = append(kept, row)
		}
	}
	stats := &modelScoringStats{configured: true}
	report.scoringStats = stats
	if len(kept) == 0 {
		return report, nil
	}
	limit := modelScoreLimit(o.Top, len(kept))
	candidates := kept[:limit]

	cache := modelScoreCache{entries: map[string]cachedModelScore{}}
	if !o.NoCache {
		loadDiskCache(o, &cache)
	}
	var misses []missCandidate
	for i := range candidates {
		if cached, ok := loadModelScore(o, &cache, candidates[i]); ok {
			stats.cacheHits++
			applyModelScore(&candidates[i], cached)
			continue
		}
		stats.cacheMisses++
		misses = append(misses, missCandidate{
			keptIdx: i,
			key:     cacheKey(o, candidates[i]),
			row:     candidates[i],
		})
	}
	if len(misses) > 0 {
		scoreFn, err := o.batchScorer()
		if err != nil {
			return Report{}, err
		}
		outcomes, err := runScoreBatches(ctx, misses, modelBatchSize, modelScoreConcurrency, scoreFn)
		if err != nil {
			return Report{}, err
		}
		for i, miss := range misses {
			outcome := outcomes[i]
			switch outcome.status {
			case "success":
				cached := cachedModelScore{
					Score:   outcome.score,
					Summary: ScrubSecrets(strings.TrimSpace(outcome.summary)),
					Reasons: scrubSlice(cleanModelReasons(outcome.reasons)),
				}
				applyModelScore(&candidates[miss.keptIdx], cached)
				if o.ContentHashes == nil || o.ContentHashes[miss.row.Path] != "" {
					storeModelScore(o, &cache, miss.key, cached)
				}
			case "inconclusive":
				markModelInconclusive(&candidates[miss.keptIdx], outcome.detail)
			default:
				candidates[miss.keptIdx].ModelVerdict = &ModelVerdict{Status: "error", Detail: sanitizeModelDetail(outcome.detail)}
			}
		}
	}

	byPath := make(map[string]*ModelVerdict, len(candidates))
	for _, row := range candidates {
		byPath[row.Path] = row.ModelVerdict
	}
	for i := range report.ReadQueue {
		if verdict, ok := byPath[report.ReadQueue[i].Path]; ok {
			report.ReadQueue[i].ModelVerdict = verdict
		}
	}
	reorder(&report)
	annotateReadItems(report.ReadQueue, "")
	if !o.NoCache {
		if err := persistDiskCache(o, &cache); err != nil {
			fmt.Fprintf(os.Stderr, "pan: model cache persist failed: %v\n", err)
		}
	}
	return report, nil
}

func (o ModelOptions) batchScorer() (func(context.Context, []ReadItem) ([]batchVerdict, error), error) {
	if o.Jev {
		client, err := newJevClient(o.BaseURL, o.Model, os.Getenv(o.APIKeyEnv), o.JevConfig)
		if err != nil {
			return nil, fmt.Errorf("create jev scorer: %w", err)
		}
		return client.scoreBatch, nil
	}
	client, err := provider.New(provider.Config{
		BaseURL: o.BaseURL, APIKey: os.Getenv(o.APIKeyEnv), Model: o.Model,
		Timeout: 90 * time.Second, MaxResponseBytes: modelResponseCap,
	})
	if err != nil {
		return nil, fmt.Errorf("create model scorer: %w", err)
	}
	prompt := o.Prompt
	if prompt == "" {
		prompt = config.Default().ReviewModelPrompt
	}
	return func(ctx context.Context, rows []ReadItem) ([]batchVerdict, error) {
		return scoreProviderBatch(ctx, client, prompt, rows)
	}, nil
}

func scoreProviderBatch(ctx context.Context, client *provider.Client, prompt string, requested []ReadItem) ([]batchVerdict, error) {
	out := make([]batchVerdict, len(requested))
	response, err := client.Complete(ctx, provider.Request{
		Messages:    []provider.Message{{Role: "user", Content: prompt + modelPrompt(requested)}},
		Temperature: float64Ptr(0),
	})
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		detail := safeModelError(err)
		for i := range out {
			out[i] = batchVerdict{status: "error", detail: detail}
		}
		return out, nil
	}
	scores, err := responseScores(response)
	if err != nil {
		detail := safeModelError(err)
		for i := range out {
			out[i] = batchVerdict{status: "error", detail: detail}
		}
		return out, nil
	}
	byIndex := make(map[int]modelScore, len(scores))
	for _, score := range scores {
		if score.Index < 0 || score.Index >= len(requested) {
			err = errors.New("provider returned an out-of-range index")
			break
		}
		if _, exists := byIndex[score.Index]; exists {
			err = errors.New("provider returned a duplicate index")
			break
		}
		byIndex[score.Index] = score
	}
	if err != nil {
		detail := safeModelError(err)
		for i := range out {
			out[i] = batchVerdict{status: "error", detail: detail}
		}
		return out, nil
	}
	for i := range requested {
		score, ok := byIndex[i]
		switch {
		case !ok:
			out[i] = batchVerdict{status: "inconclusive", detail: "no score returned for this row"}
		case score.Score < minModelScore || score.Score > maxModelScore:
			out[i] = batchVerdict{status: "inconclusive", detail: fmt.Sprintf("score %d outside %d-%d", score.Score, minModelScore, maxModelScore)}
		default:
			out[i] = batchVerdict{status: "success", score: score.Score, summary: score.Summary, reasons: score.Reasons}
		}
	}
	return out, nil
}

func responseScores(response provider.Response) ([]modelScore, error) {
	if len(response.Choices) == 0 {
		return nil, errors.New("provider returned no choices")
	}
	return parseModelScores(response.Choices[0].Message.Content)
}

func modelPrompt(rows []ReadItem) string {
	type row struct {
		Index      int      `json:"index"`
		Path       string   `json:"path"`
		Score      int      `json:"deterministic_score"`
		Why        []string `json:"why"`
		Lane       string   `json:"lane"`
		EvidenceID string   `json:"evidence_id"`
	}
	payload := make([]row, len(rows))
	for i, item := range rows {
		payload[i] = row{i, item.Path, item.Score, item.Why, item.Lane, item.EvidenceID}
	}
	data, _ := json.Marshal(payload)
	return string(data)
}

func parseModelScores(content string) ([]modelScore, error) {
	content = strings.TrimSpace(content)
	if !strings.HasPrefix(content, "[") {
		return nil, errors.New("provider returned invalid score JSON")
	}
	var raw []map[string]json.RawMessage
	if err := json.Unmarshal([]byte(content), &raw); err != nil {
		return nil, errors.New("provider returned invalid score JSON")
	}
	for _, row := range raw {
		if row["index"] == nil || row["score"] == nil || bytes.Equal(row["index"], []byte("null")) || bytes.Equal(row["score"], []byte("null")) {
			return nil, errors.New("provider verdict is missing index or score")
		}
	}
	var scores []modelScore
	decoder := json.NewDecoder(strings.NewReader(content))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&scores); err != nil {
		return nil, errors.New("provider returned invalid score JSON")
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return nil, errors.New("provider returned trailing score JSON")
	}
	return scores, nil
}

func applyModelScore(row *ReadItem, score cachedModelScore) {
	row.ModelVerdict = &ModelVerdict{Status: "success", Score: score.Score, Summary: score.Summary, Reasons: append([]string(nil), score.Reasons...)}
}

// Model score contract: the judge returns one score per row within
// [minModelScore, maxModelScore] (see modelPrompt).
const (
	minModelScore = 1
	maxModelScore = 5
)

func markModelInconclusive(row *ReadItem, detail string) {
	row.ModelVerdict = &ModelVerdict{Status: "inconclusive", Detail: sanitizeModelDetail(detail)}
}

func safeModelError(err error) string {
	if err == nil {
		return "unknown"
	}
	var httpErr *provider.HTTPError
	if errors.As(err, &httpErr) {
		return fmt.Sprintf("provider HTTP %d", httpErr.StatusCode)
	}
	if errors.Is(err, context.Canceled) {
		return "cancelled"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "deadline exceeded"
	}
	return "provider or verdict validation failed"
}

func sanitizeModelDetail(detail string) string {
	return strings.NewReplacer("\n", " ", "\r", " ").Replace(detail)
}

func cleanModelReasons(reasons []string) []string {
	result := make([]string, 0, len(reasons))
	for _, reason := range reasons {
		if reason = strings.TrimSpace(reason); reason != "" {
			result = append(result, reason)
		}
	}
	return result
}

func float64Ptr(value float64) *float64 { return &value }

// Successful verdicts move only among successful kept positions. All other
// rows retain their deterministic positions and every row retains its lane.
func reorder(report *Report) {
	positions := []int{}
	rows := []ReadItem{}
	for i, row := range report.ReadQueue {
		if row.Lane == LaneKept && row.ModelVerdict != nil && row.ModelVerdict.Status == "success" {
			positions = append(positions, i)
			rows = append(rows, row)
		}
	}
	slices.SortStableFunc(rows, func(a, b ReadItem) int { return b.ModelVerdict.Score - a.ModelVerdict.Score })
	for i, position := range positions {
		report.ReadQueue[position] = rows[i]
	}
	for i := range report.ReadQueue {
		report.ReadQueue[i].Rank = i + 1
	}
	if len(report.Rationale) > 0 {
		report.Rationale = rationale(report.ReadQueue, len(report.Rationale))
	}
	if report.CullLedger != nil {
		ledger := *report.CullLedger
		existing := make(map[string]CullEntry, len(ledger.Entries))
		for _, entry := range ledger.Entries {
			existing[entry.Path] = entry
		}
		ledger.Entries = make([]CullEntry, len(report.ReadQueue))
		for i, row := range report.ReadQueue {
			entry := existing[row.Path]
			entry.Rank = row.Rank
			ledger.Entries[i] = entry
		}
		report.CullLedger = &ledger
	}
}
