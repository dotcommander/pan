package review

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/dotcommander/pan/internal/config"
)

const (
	jevErrorBodyLimit = 4 << 10
	jevQuestionID     = "q0"
)

// verdictPolicyDigest computes the sha256 hex digest over the Jev rubric task,
// instruction, and 5 level descriptions joined by NUL bytes.
func verdictPolicyDigest(cfg config.JevRules) string {
	cfg = cfg.Normalized()
	parts := make([]string, 0, 2+len(cfg.Levels))
	parts = append(parts, cfg.Task, cfg.Instruction)
	parts = append(parts, cfg.Levels...)
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:])
}

type jevWireRequest struct {
	State     string                     `json:"state"`
	Model     string                     `json:"model"`
	Questions map[string]jevWireQuestion `json:"questions"`
}

type jevWireQuestion struct {
	Type         string   `json:"type"`
	Instructions string   `json:"instructions"`
	Criteria     []string `json:"criteria"`
}

type jevWireResponse struct {
	Model   string                   `json:"model"`
	Answers map[string]jevWireAnswer `json:"answers"`
}

type jevWireAnswer struct {
	Type  string   `json:"type"`
	Score *float64 `json:"score,omitempty"`
}

type jevClient struct {
	endpoint string
	model    string
	apiKey   string
	rules    config.JevRules
	http     *http.Client
}

func newJevClient(baseURL, model, apiKey string, rules config.JevRules) (*jevClient, error) {
	rules = rules.Normalized()
	u, err := url.Parse(baseURL)
	if err != nil || u == nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return nil, errors.New("jev requires an absolute HTTP(S) base URL")
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("jev base URL cannot contain credentials, query, or fragment")
	}
	if u.Scheme == "http" && apiKey != "" && !isLoopbackEndpoint(u.Hostname()) {
		return nil, errors.New("jev requires https:// for non-loopback endpoints when credentials are configured")
	}
	timeout := rules.Timeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.MaxIdleConnsPerHost = 16
	client := &http.Client{
		Timeout:   timeout,
		Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	return &jevClient{
		endpoint: u.String(),
		model:    model,
		apiKey:   apiKey,
		rules:    rules,
		http:     client,
	}, nil
}

func isLoopbackEndpoint(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// scoreBatch scores each row sequentially through the Jev Score endpoint. The
// outer runScoreBatches pool bounds total concurrency at 4 batch workers.
func (c *jevClient) scoreBatch(ctx context.Context, rows []ReadItem) ([]batchVerdict, error) {
	results := make([]batchVerdict, len(rows))
	for i, row := range rows {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		verdict, err := c.scoreOne(ctx, row)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			results[i] = batchVerdict{status: "error", detail: safeJevError(err)}
			continue
		}
		results[i] = verdict
	}
	return results, nil
}

func (c *jevClient) scoreOne(ctx context.Context, row ReadItem) (batchVerdict, error) {
	state := modelPrompt([]ReadItem{row})
	body, err := json.Marshal(jevWireRequest{
		State: state,
		Model: c.model,
		Questions: map[string]jevWireQuestion{
			jevQuestionID: {
				Type:         "score",
				Instructions: c.rules.Instruction,
				Criteria:     c.rules.Levels,
			},
		},
	})
	if err != nil {
		return batchVerdict{}, fmt.Errorf("encode jev request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(body))
	if err != nil {
		return batchVerdict{}, errors.New("construct jev request")
	}
	req.Header.Set("Content-Type", "application/json")
	if c.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.apiKey)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return batchVerdict{}, ctx.Err()
		}
		return batchVerdict{}, errors.New("jev transport failed")
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, jevErrorBodyLimit))
		_ = resp.Body.Close()
	}()
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return batchVerdict{}, &jevHTTPError{statusCode: resp.StatusCode}
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, modelResponseCap+1))
	if err != nil {
		return batchVerdict{}, errors.New("read jev response")
	}
	if len(data) > modelResponseCap {
		return batchVerdict{}, errors.New("jev response exceeds byte limit")
	}
	var wire jevWireResponse
	if err := json.Unmarshal(data, &wire); err != nil {
		return batchVerdict{}, errors.New("invalid jev response JSON")
	}
	ans, ok := wire.Answers[jevQuestionID]
	if !ok || ans.Type != "score" || ans.Score == nil || math.IsNaN(*ans.Score) || math.IsInf(*ans.Score, 0) {
		return batchVerdict{status: "inconclusive", detail: "jev response missing valid score answer"}, nil
	}
	score := int(math.Round(*ans.Score)) + 1
	if score < minModelScore || score > maxModelScore {
		return batchVerdict{status: "inconclusive", detail: fmt.Sprintf("jev score %d outside %d-%d", score, minModelScore, maxModelScore)}, nil
	}
	return batchVerdict{status: "success", score: score}, nil
}

type jevHTTPError struct{ statusCode int }

func (e *jevHTTPError) Error() string { return fmt.Sprintf("jev HTTP %d", e.statusCode) }

func safeJevError(err error) string {
	var httpErr *jevHTTPError
	if errors.As(err, &httpErr) {
		return fmt.Sprintf("provider HTTP %d", httpErr.statusCode)
	}
	if errors.Is(err, context.Canceled) {
		return "cancelled"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "deadline exceeded"
	}
	return "jev provider or verdict validation failed"
}
