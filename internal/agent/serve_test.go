package agent

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dotcommander/pan/internal/analyze"
	"github.com/dotcommander/pan/internal/config"
	"github.com/dotcommander/pan/internal/eval"
	"github.com/dotcommander/pan/internal/review"
	"github.com/dotcommander/pan/internal/scan"
)

type serveTestBackend struct{}

func (serveTestBackend) AgentStatus(context.Context) (StatusSummary, error) {
	return StatusSummary{Repository: "/fixture", Schema: analyze.SchemaVersion}, nil
}
func (serveTestBackend) AgentSnapshotStatus(context.Context) (SnapshotStatus, error) {
	return SnapshotStatus{Ready: true, Root: "/fixture", Source: "live", SnapshotID: "snap-1", Rebuilds: 1, Complete: true}, nil
}
func (serveTestBackend) AgentOverview(context.Context) (scan.OverviewReport, error) {
	return scan.OverviewReport{}, nil
}
func (serveTestBackend) AgentSymbols(context.Context, string, int) ([]analyze.Symbol, error) {
	return nil, nil
}
func (serveTestBackend) AgentReport(context.Context) (review.Document, error) {
	return fixedDocument(), nil
}
func (serveTestBackend) AgentMapRender(context.Context, string) (string, error) { return "map", nil }
func (serveTestBackend) AgentMapStatus(context.Context) (MapStatus, error) {
	return MapStatus{Root: "/fixture"}, nil
}
func (serveTestBackend) AgentSymbolFind(context.Context, string) (any, error) {
	return map[string]any{"matches": []string{"match"}}, nil
}
func (serveTestBackend) AgentFileExplain(context.Context, string) (any, error) {
	return map[string]string{"path": "a.go"}, nil
}
func (serveTestBackend) AgentFileContext(context.Context, string, string, string, int) (any, error) {
	return map[string]string{"query": "Main"}, nil
}

func TestRunServeAnswersEveryNDJSONRequest(t *testing.T) {
	t.Parallel()
	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":"one","method":"pan/status"}`,
		`{"jsonrpc":"2.0","id":"two","method":"pan/status"}`,
	}, "\n") + "\n"
	var output bytes.Buffer
	if err := RunServe(context.Background(), bufio.NewReader(strings.NewReader(input)), &output, serveTestBackend{}); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(output.String()), "\n")
	if len(lines) != 2 || !strings.Contains(lines[0], `"id":"one"`) || !strings.Contains(lines[1], `"id":"two"`) {
		t.Fatalf("responses = %q", output.String())
	}
}

func TestRunServeMapsPanMethods(t *testing.T) {
	t.Parallel()
	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"map/render","params":{"format":"compact"}}`,
		`{"jsonrpc":"2.0","id":2,"method":"map/status"}`,
		`{"jsonrpc":"2.0","id":3,"method":"symbol/find","params":{"query":"Main"}}`,
		`{"jsonrpc":"2.0","id":4,"method":"file/explain","params":{"path":"a.go"}}`,
		`{"jsonrpc":"2.0","id":5,"method":"file/context","params":{"query":"Main"}}`,
	}, "\n") + "\n"
	var output bytes.Buffer
	if err := RunServe(context.Background(), bufio.NewReader(strings.NewReader(input)), &output, serveTestBackend{}); err != nil {
		t.Fatal(err)
	}
	if lines := strings.Split(strings.TrimSpace(output.String()), "\n"); len(lines) != 5 {
		t.Fatalf("responses = %q", output.String())
	}
}

type changingServeBackend struct{ calls int }

func (b *changingServeBackend) AgentStatus(context.Context) (StatusSummary, error) {
	return StatusSummary{}, nil
}
func (b *changingServeBackend) AgentSnapshotStatus(context.Context) (SnapshotStatus, error) {
	return SnapshotStatus{}, nil
}
func (b *changingServeBackend) AgentOverview(context.Context) (scan.OverviewReport, error) {
	return scan.OverviewReport{}, nil
}
func (b *changingServeBackend) AgentSymbols(context.Context, string, int) ([]analyze.Symbol, error) {
	return nil, nil
}
func (b *changingServeBackend) AgentReport(context.Context) (review.Document, error) {
	return fixedDocument(), nil
}
func (b *changingServeBackend) AgentMapRender(context.Context, string) (string, error) {
	return "", nil
}
func (b *changingServeBackend) AgentMapStatus(context.Context) (MapStatus, error) {
	b.calls++
	return MapStatus{BuiltAt: fmt.Sprintf("build-%d", b.calls)}, nil
}
func (b *changingServeBackend) AgentSymbolFind(context.Context, string) (any, error) { return nil, nil }
func (b *changingServeBackend) AgentFileExplain(context.Context, string) (any, error) {
	return nil, nil
}
func (b *changingServeBackend) AgentFileContext(context.Context, string, string, string, int) (any, error) {
	return nil, nil
}

func TestRunServeRefreshesBackendForEveryNDJSONRequest(t *testing.T) {
	t.Parallel()
	backend := &changingServeBackend{}
	input := `{"jsonrpc":"2.0","id":1,"method":"map/status"}` + "\n" + `{"jsonrpc":"2.0","id":2,"method":"map/status"}` + "\n"
	var output bytes.Buffer
	if err := RunServe(context.Background(), bufio.NewReader(strings.NewReader(input)), &output, backend); err != nil {
		t.Fatal(err)
	}
	if backend.calls != 2 || !strings.Contains(output.String(), "build-1") || !strings.Contains(output.String(), "build-2") {
		t.Fatalf("calls=%d responses=%q", backend.calls, output.String())
	}
}

type failingServeWriter struct{ calls int }

func (w *failingServeWriter) Write([]byte) (int, error) {
	w.calls++
	return 0, fmt.Errorf("fixture output closed")
}

func TestRunServeAnswersSnapshotStatus(t *testing.T) {
	t.Parallel()
	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":7,"method":"snapshot/status"}`,
		`{"jsonrpc":"2.0","id":8,"method":"snapshot/status","params":{}}`,
		`{"jsonrpc":"2.0","id":9,"method":"snapshot/status","params":{"query":"ignored is still an object"}}`,
	}, "\n") + "\n"
	var output bytes.Buffer
	if err := RunServe(context.Background(), bufio.NewReader(strings.NewReader(input)), &output, serveTestBackend{}); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(output.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("responses = %q", output.String())
	}
	for _, line := range lines {
		for _, want := range []string{`"ready":true`, `"source":"live"`, `"snapshot_id":"snap-1"`, `"rebuilds":1`} {
			if !strings.Contains(line, want) {
				t.Fatalf("response %q missing %s", line, want)
			}
		}
	}
}

func TestRunServeStopsAfterResponseWriteFailure(t *testing.T) {
	t.Parallel()
	writer := &failingServeWriter{}
	backend := &changingServeBackend{}
	input := strings.Repeat("{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"map/status\"}\n", 3)
	if err := RunServe(context.Background(), bufio.NewReader(strings.NewReader(input)), writer, backend); err == nil {
		t.Fatal("ignored write error")
	}
	if writer.calls != 1 || backend.calls != 1 {
		t.Fatalf("writes=%d dispatches=%d", writer.calls, backend.calls)
	}
}

func TestMalformedServeIDsAreNotEchoed(t *testing.T) {
	t.Parallel()
	for _, id := range []string{"null", "true", "[]", "{}"} {
		t.Run(id, func(t *testing.T) {
			t.Parallel()
			req, failure := decodeServeRequest([]byte(fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"method":"pan/status"}`, id)))
			if failure == nil || string(serveFailureID(req)) != "null" {
				t.Fatalf("id=%s failure=%v echoed=%s", id, failure, serveFailureID(req))
			}
		})
	}
}

type cancelingServeBackend struct {
	serveTestBackend
	cancel context.CancelFunc
}

func (c *cancelingServeBackend) AgentStatus(ctx context.Context) (StatusSummary, error) {
	if c.cancel != nil {
		c.cancel()
	}
	return StatusSummary{}, context.Canceled
}

func TestRunServeTerminatesOnContextCancellationDuringRequest(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	backend := &cancelingServeBackend{cancel: cancel}
	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":"req1","method":"pan/status"}`,
		`{"jsonrpc":"2.0","id":"req2","method":"pan/status"}`,
	}, "\n") + "\n"
	var out bytes.Buffer
	err := RunServe(ctx, bufio.NewReader(strings.NewReader(input)), &out, backend)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 1 {
		t.Fatalf("expected exactly 1 response line before termination, got %d: %v", len(lines), lines)
	}
	if !strings.Contains(lines[0], `"req1"`) || !strings.Contains(lines[0], `"code":-32000`) {
		t.Fatalf("unexpected response line: %s", lines[0])
	}
}

type sessionServeBackend struct {
	serveTestBackend
	verified int
}

func (b *sessionServeBackend) AgentContext(_ context.Context, doc review.Document, rows []review.ReadItem, budget int) (ContextPacket, error) {
	return ContextPacket{Schema: ContextSchema, ReportID: doc.ReportID, BudgetBytes: budget, Targets: make([]ContextTarget, len(rows))}, nil
}

func (b *sessionServeBackend) AgentVerify(context.Context, review.Document) error {
	b.verified++
	return nil
}

func TestRunServeReviewQueryContextAndFeedback(t *testing.T) {
	t.Parallel()
	backend := &sessionServeBackend{}
	var recorded []eval.OutcomeRecord
	writer := func(_ context.Context, r eval.OutcomeRecord) error {
		recorded = append(recorded, r)
		return nil
	}
	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"review/query","params":{"limit":1}}`,
		`{"jsonrpc":"2.0","id":2,"method":"review/context","params":{"target_ids":["ev-1"],"budget_bytes":4096}}`,
		`{"jsonrpc":"2.0","id":3,"method":"review/feedback","params":{"report_id":"report-1","evidence_id":"ev-1","verdict":"confirmed","files_opened":1,"tool_calls":2,"review_ms":3}}`,
	}, "\n") + "\n"
	var out bytes.Buffer
	if err := RunServeWithOptions(context.Background(), bufio.NewReader(strings.NewReader(input)), &out, backend, writer, 0); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("lines = %q", out.String())
	}
	if !strings.Contains(lines[0], `"count":1`) || !strings.Contains(lines[1], `"budget_bytes":4096`) || !strings.Contains(lines[2], `"recorded":true`) {
		t.Fatalf("unexpected responses: %s", out.String())
	}
	if backend.verified != 2 || len(recorded) != 1 || recorded[0].Verdict != eval.VerdictConfirmed {
		t.Fatalf("verified=%d recorded=%+v", backend.verified, recorded)
	}

	var disabledOut bytes.Buffer
	disabledInput := `{"jsonrpc":"2.0","id":4,"method":"review/feedback","params":{"report_id":"report-1","evidence_id":"ev-1","verdict":"confirmed"}}` + "\n"
	if err := RunServe(context.Background(), bufio.NewReader(strings.NewReader(disabledInput)), &disabledOut, backend); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(disabledOut.String(), `"code":-32000`) || !strings.Contains(disabledOut.String(), "feedback ledger disabled") {
		t.Fatalf("expected disabled feedback error, got %s", disabledOut.String())
	}
}

func TestRunServeMethodsBriefAndImpact(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "app.go"), []byte("package app\nfunc Handle() {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "app_test.go"), []byte("package app\nfunc TestHandle() { Handle() }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{MaxFiles: 20, MaxFileBytes: 4096, MaxTotalBytes: 16384, MaxNodes: 50, MaxInstructions: 5, OutputBudget: 4096, CommandTimeout: time.Second}
	state := NewSession(analyze.Workspace{Config: cfg, LiveOnly: true}, root)

	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"pan/methods"}`,
		`{"jsonrpc":"2.0","id":2,"method":"context/brief","params":{"intent":"handle request","budget":4000}}`,
		`{"jsonrpc":"2.0","id":3,"method":"file/impact","params":{"path":"app.go"}}`,
		`{"jsonrpc":"2.0","id":4,"method":"context/brief","params":{"intent":"bad","budget":-1}}`,
		`{"jsonrpc":"2.0","id":5,"method":"file/impact","params":{"path":"   "}}`,
		`{"jsonrpc":"2.0","id":6,"method":"snapshot/status"}`,
	}, "\n") + "\n"
	var out bytes.Buffer
	if err := RunServe(context.Background(), bufio.NewReader(strings.NewReader(input)), &out, state); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 6 {
		t.Fatalf("want 6 responses, got %d:\n%s", len(lines), out.String())
	}
	for _, want := range []string{`"pan/methods"`, `"context/brief"`, `"file/impact"`, `"review/trace"`} {
		if !strings.Contains(lines[0], want) {
			t.Fatalf("pan/methods missing %s: %s", want, lines[0])
		}
	}
	if !strings.Contains(lines[1], `"result":`) || !strings.Contains(lines[1], `"app.go"`) {
		t.Fatalf("context/brief response: %s", lines[1])
	}
	for _, want := range []string{`"entries":`, `"coverage":`, `"budget":`, `"map":`} {
		if !strings.Contains(lines[1], want) {
			t.Fatalf("context/brief missing %s: %s", want, lines[1])
		}
	}
	if strings.Contains(lines[1], `"Snapshot":`) || strings.Contains(lines[1], `"snapshot":`) {
		t.Fatalf("context/brief must omit raw snapshot: %s", lines[1])
	}
	if !strings.Contains(lines[2], `"result":`) || !strings.Contains(lines[2], `"app_test.go"`) {
		t.Fatalf("file/impact response: %s", lines[2])
	}
	if !strings.Contains(lines[3], `"code":-32602`) || !strings.Contains(lines[3], "budget must not be negative") {
		t.Fatalf("negative budget response: %s", lines[3])
	}
	if !strings.Contains(lines[4], `"code":-32602`) || !strings.Contains(lines[4], "path must not be empty") {
		t.Fatalf("empty path response: %s", lines[4])
	}
	if !strings.Contains(lines[5], `"rebuilds":1`) {
		t.Fatalf("expected single snapshot build across session, got: %s", lines[5])
	}
}
