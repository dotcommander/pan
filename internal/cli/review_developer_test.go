package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dotcommander/pan/internal/cli"
	"github.com/dotcommander/pan/internal/retrieval"
)

func TestReviewTraceFirstReadAndAgent(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	client := t.TempDir()
	traceFixture(t, root, "pay.go", `package pay
import "net/http"
func ProcessPayment() {}
func Checkout(w http.ResponseWriter, r *http.Request) { ProcessPayment() }
func Routes() { http.HandleFunc("POST /payments", Checkout) }
`)
	traceFixture(t, root, "pay_test.go", `package pay
import "testing"
func TestProcessPayment(t *testing.T) { ProcessPayment() }
`)
	traceFixture(t, client, "pay.ts", `fetch("/payments", {method:"POST"})`)
	canonical, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	args := []string{"--repo", root, "review", "trace", "ProcessPayment", "--client", client}
	if err := cli.Run(context.Background(), args, newTestDeps(&out)); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"First caller: Checkout", "First test (direct): TestProcessPayment", filepath.Join(canonical, "pay.go") + ":4:", "HTTP candidate: POST /payments"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("missing %q in %q", want, out.String())
		}
	}
	if strings.Count(out.String(), "\n") != 4 || strings.Contains(out.String(), "schema_version") {
		t.Fatalf("unexpected first read: %q", out.String())
	}
	out.Reset()
	deps := newTestDeps(&out)
	deps.In = strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"review/trace","params":{"selector":"ProcessPayment","client":"/private"}}
{"jsonrpc":"2.0","id":2,"method":"review/trace","params":{"selector":"ProcessPayment"}}
`)
	if err := cli.Run(context.Background(), []string{"--repo", root, "agent", "serve", "--client", client}, deps); err != nil {
		t.Fatal(err)
	}
	decoder := json.NewDecoder(&out)
	var invalid struct {
		Error struct{ Code int }
	}
	if err := decoder.Decode(&invalid); err != nil || invalid.Error.Code != -32602 {
		t.Fatalf("unscoped client accepted: %+v, %v", invalid, err)
	}
	var response struct{ Result retrieval.TraceFirstRead }
	if err := decoder.Decode(&response); err != nil || response.Result.Caller == nil || response.Result.Test == nil ||
		response.Result.Service == nil || response.Result.Service.Hops[0].Confidence != "candidate" {
		t.Fatalf("missing first read evidence: %+v, %v", response, err)
	}
}

func TestReviewHTTPCrossRepositoryChange(t *testing.T) {
	t.Parallel()
	backend, client := t.TempDir(), t.TempDir()
	src := `package api
import "net/http"
func Checkout(w http.ResponseWriter, r *http.Request) {}
func Status(w http.ResponseWriter, r *http.Request) {}
func Routes() {
	http.HandleFunc("POST /payments", Checkout)
	http.HandleFunc("GET /status", Status)
}
`
	traceFixture(t, backend, "routes.go", src)
	for _, args := range [][]string{
		{"init", "-q"}, {"add", "routes.go"},
		{"-c", "user.name=Pan Test", "-c", "user.email=pan@example.invalid", "commit", "-qm", "base"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = backend
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, output)
		}
	}
	traceFixture(t, backend, "routes.go", strings.Replace(src, "POST /payments", "PUT /v2/payments", 1))
	traceFixture(t, client, "index.ts", `fetch("/payments?checkout=1", {method:"POST"})
fetch("/status", {method:"PUT"})
fetch("/existing-dangling")
fetch(url, {method:"POST"})
fetch("/v2/payments", {method:"PUT"})
`)
	var out bytes.Buffer
	args := []string{"--repo", backend, "--format", "json", "review", "http", "--base", "HEAD", "--client", client, "--client", filepath.Join(client, "missing")}
	if err := cli.Run(context.Background(), args, newTestDeps(&out)); err != nil {
		t.Fatal(err)
	}
	var envelope struct{ Result retrieval.HTTPReview }
	if err := json.Unmarshal(out.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	r := envelope.Result
	if len(r.Changes) != 1 || r.Changes[0].Kind != "candidate_replacement" ||
		r.Changes[0].Before.Path != "/payments" || r.Changes[0].After.Path != "/v2/payments" ||
		r.Changes[0].After.Method != "PUT" || r.Changes[0].Before.Site.Line != 6 {
		t.Fatalf("unexpected route change: %s", out.String())
	}
	if len(r.Findings) != 3 || r.Findings[0].Kind != "lost_observed_match" ||
		r.Findings[0].Request.Site.Line != 1 || r.Findings[0].After[0].Path != "/v2/payments" ||
		r.Findings[1].Kind != "method_mismatch_in_observed_source" || r.Findings[2].Kind != "unmatched_in_observed_source" {
		t.Fatalf("unexpected findings: %+v", r.Findings)
	}
	if len(r.Gaps) != 1 || !strings.Contains(r.Gaps[0].Reason, "dynamic fetch") || len(r.Coverage) != 3 ||
		r.Coverage[2].State != "unavailable" {
		t.Fatalf("coverage gap missing: %+v %+v", r.Coverage, r.Gaps)
	}
}
