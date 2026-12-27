package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dotcommander/pan/internal/analyze"
	"github.com/dotcommander/pan/internal/cli"
	"github.com/dotcommander/pan/internal/config"
)

func newAgentDeps(input string) cli.Deps {
	cfg := config.Config{MaxFiles: 100, MaxFileBytes: 1024, MaxTotalBytes: 4096, MaxNodes: 20, OutputBudget: 1024, CommandTimeout: time.Second}
	return cli.Deps{Workspace: analyze.Workspace{Config: cfg}, In: strings.NewReader(input)}
}

// TestAgentServeStatusAndReportOverStdin exercises the unified JSON-RPC 2.0
// stdin wiring: requests flow through Deps.In and receive one NDJSON response each.
func TestAgentServeStatusAndReportOverStdin(t *testing.T) {
	t.Parallel()
	input := `{"jsonrpc":"2.0","id":"s1","method":"pan/status"}` + "\n" +
		`{"jsonrpc":"2.0","id":"r1","method":"pan/report"}` + "\n" +
		`{"jsonrpc":"2.0","id":"q1","method":"review/query","params":{"limit":2}}` + "\n"
	var out bytes.Buffer
	deps := newAgentDeps(input)
	deps.Out = &out
	if err := cli.Run(context.Background(), []string{"--repo", basicGoRepo(), "agent"}, deps); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimRight(out.String(), "\n"), "\n")
	if len(lines) != 3 {
		t.Fatalf("want 3 responses, got %d:\n%s", len(lines), out.String())
	}
	if !strings.Contains(lines[0], `"id":"s1"`) || !strings.Contains(lines[0], `"schema":"pan/v1"`) {
		t.Fatalf("status response: %s", lines[0])
	}
	if !strings.Contains(lines[1], `"id":"r1"`) || !strings.Contains(lines[1], `"schema":"pan.review-report/v1"`) ||
		!strings.Contains(lines[1], `"report_id"`) {
		t.Fatalf("report response: %s", lines[1])
	}
	if !strings.Contains(lines[2], `"id":"q1"`) || !strings.Contains(lines[2], `"summaries"`) {
		t.Fatalf("query response: %s", lines[2])
	}
}

// TestAgentServeIsDeterministic proves identical request sessions over the
// same repository yield byte-identical output.
func TestAgentServeIsDeterministic(t *testing.T) {
	t.Parallel()
	input := `{"jsonrpc":"2.0","id":"r","method":"pan/report"}` + "\n"
	var first, second bytes.Buffer
	depsOne := newAgentDeps(input)
	depsOne.Out = &first
	depsTwo := newAgentDeps(input)
	depsTwo.Out = &second
	args := []string{"--repo", basicGoRepo(), "agent", "serve"}
	if err := cli.Run(context.Background(), args, depsOne); err != nil {
		t.Fatal(err)
	}
	if err := cli.Run(context.Background(), args, depsTwo); err != nil {
		t.Fatal(err)
	}
	if first.String() == "" {
		t.Fatal("agent serve produced no output")
	}
	if first.String() != second.String() {
		t.Fatalf("agent serve is not deterministic:\n%s\n---\n%s", first.String(), second.String())
	}
}

func TestScanDoctorEmitsHealthReport(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	err := cli.Run(context.Background(), []string{"--repo", basicGoRepo(), "--format", "json", "scan", "doctor"}, newTestDeps(&out))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`"schema_version": "pan/v1"`,
		`"schema": "pan.doctor/v1"`,
		`"config"`,
		`"analysis"`,
		`"git"`,
	} {
		if !bytes.Contains(out.Bytes(), []byte(want)) {
			t.Fatalf("output missing %q:\n%s", want, out.String())
		}
	}
}

func TestAgentDirectOutcomesFlagAndRejectsStdio(t *testing.T) {
	t.Parallel()
	repo := basicGoRepo()
	outcomes := filepath.Join(t.TempDir(), "outcomes.jsonl")

	var queryOut bytes.Buffer
	queryDeps := newAgentDeps(`{"jsonrpc":"2.0","id":1,"method":"review/query","params":{"limit":1}}` + "\n")
	queryDeps.Out = &queryOut
	if err := cli.Run(context.Background(), []string{"--repo", repo, "agent"}, queryDeps); err != nil {
		t.Fatalf("agent query failed: %v", err)
	}
	var queryResp struct {
		Result struct {
			ReportID  string `json:"report_id"`
			Summaries []struct {
				EvidenceID string `json:"evidence_id"`
			} `json:"summaries"`
		} `json:"result"`
	}
	if err := json.Unmarshal(queryOut.Bytes(), &queryResp); err != nil {
		t.Fatalf("decode query response %q: %v", queryOut.String(), err)
	}
	if queryResp.Result.ReportID == "" || len(queryResp.Result.Summaries) == 0 {
		t.Fatalf("unexpected query result: %s", queryOut.String())
	}

	feedbackReq, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      2,
		"method":  "review/feedback",
		"params": map[string]any{
			"report_id":    queryResp.Result.ReportID,
			"evidence_id":  queryResp.Result.Summaries[0].EvidenceID,
			"verdict":      "confirmed",
			"files_opened": 1,
			"tool_calls":   1,
			"review_ms":    5,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	var fbOut bytes.Buffer
	fbDeps := newAgentDeps(string(feedbackReq) + "\n")
	fbDeps.Out = &fbOut
	fbDeps.Err = &bytes.Buffer{}
	if err := cli.Run(context.Background(), []string{"--repo", repo, "agent", "--outcomes", outcomes}, fbDeps); err != nil {
		t.Fatalf("agent --outcomes failed: %v", err)
	}
	if !strings.Contains(fbOut.String(), `"recorded":true`) {
		t.Fatalf("feedback response = %q, want recorded:true", fbOut.String())
	}
	data, err := os.ReadFile(outcomes)
	if err != nil || !strings.Contains(string(data), `"verdict":"confirmed"`) {
		t.Fatalf("outcomes file = %q err = %v", string(data), err)
	}

	stdioDeps := newAgentDeps("")
	stdioDeps.Out = &bytes.Buffer{}
	stdioDeps.Err = &bytes.Buffer{}
	if err := cli.Run(context.Background(), []string{"--repo", repo, "agent", "stdio"}, stdioDeps); err == nil {
		t.Fatal("expected `pan agent stdio` to fail")
	}
}
