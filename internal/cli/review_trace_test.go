package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/dotcommander/pan/internal/cli"
	"github.com/dotcommander/pan/internal/retrieval"
)

func TestReviewTrace(t *testing.T) {
	t.Parallel()
	backend, client, second := t.TempDir(), t.TempDir(), t.TempDir()
	traceFixture(t, backend, "pay.go", `package pay
import http "net/http"
func ProcessPayment() {}
func Checkout(w http.ResponseWriter, r *http.Request) { ProcessPayment(); Checkout(w, r) }
func Routes() { http.HandleFunc("POST /payments", Checkout) }
`)
	traceFixture(t, backend, "pay_test.go", `package pay
import "testing"
func TestProcessPayment(t *testing.T) { ProcessPayment() }
func TestDecoy(t *testing.T) { _ = "ProcessPayment()" }
`)
	traceFixture(t, backend, "checkout_test.go", `package pay
import "testing"
func TestCheckout(t *testing.T) { Checkout(nil, nil) }
`)
	traceFixture(t, backend, "other/decoy.go", `package other
func ProcessPayment() {}
func Checkout() { ProcessPayment() }
`)
	traceFixture(t, client, "pay.ts", `fetch("/payments?source=web#button", {method: "POST"});
fetch("/payments");
fetch("/payments", {method: verb});
// fetch("/payments", {method: "POST"});
fetch("/payments", {["method"]: "POST"});
`)
	traceFixture(t, client, "shadow.ts", `const fetch = customFetch;
fetch("/payments", {method: "POST"});
`)
	traceFixture(t, second, "checkout.ts", `fetch("/payments", {method: "POST"});`)
	missing := filepath.Join(client, "missing")
	selector := "file:pay.go:ProcessPayment"
	review := func(flags ...string) (retrieval.TraceReport, error) {
		t.Helper()
		var out bytes.Buffer
		args := append([]string{"--repo", backend, "--format", "json"}, flags...)
		err := cli.Run(context.Background(), args, newTestDeps(&out))
		var envelope struct{ Result retrieval.TraceReport }
		if err == nil {
			if decodeErr := json.Unmarshal(out.Bytes(), &envelope); decodeErr != nil {
				t.Fatal(decodeErr)
			}
		}
		return envelope.Result, err
	}
	report, err := review("review", "trace", selector, "--client", client, "--client", missing, "--client", second)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Callers) != 1 || report.Callers[0].Symbol.Name != "Checkout" ||
		report.Callers[0].Path[0].Site.Line != 4 || report.Callers[0].Path[0].Destination.Line != 3 {
		t.Fatalf("unexpected callers: %+v", report.Callers)
	}
	if len(report.Tests) != 2 || report.Tests[0].Symbol.Name != "TestProcessPayment" ||
		report.Tests[0].Kind != "direct_test" || report.Tests[0].Path[0].Site.Line != 3 ||
		report.Tests[1].Symbol.Name != "TestCheckout" || report.Tests[1].Kind != "linked_test" ||
		len(report.Tests[1].Path) != 2 || report.Tests[1].Path[0].Site.Path != "checkout_test.go" {
		t.Fatalf("unexpected tests: %+v", report.Tests)
	}
	if len(report.Services) != 2 || len(report.UnresolvedJoins) != 1 || report.UnresolvedJoins[0].Request.Method != "GET" {
		t.Fatalf("unexpected services or unresolved joins: %+v %+v", report.Services, report.UnresolvedJoins)
	}
	for _, service := range report.Services {
		if len(service.Hops) != 3 || service.Hops[0].Site.Line != 1 || service.Hops[0].Confidence != "candidate" ||
			service.Hops[0].Destination.Line != 5 || service.Hops[1].Destination.Line != 4 || service.Hops[2].Destination.Line != 3 {
			t.Fatalf("unexpected HTTP evidence: %+v", service)
		}
	}
	if len(report.Coverage) != 4 {
		t.Fatalf("unexpected root coverage: %+v", report.Coverage)
	}
	states := map[string]string{}
	for _, coverage := range report.Coverage {
		states[filepath.Base(coverage.Root)] = coverage.State
		if coverage.State != "unavailable" && coverage.Analysis.Snapshot == nil {
			t.Fatalf("missing capture receipt: %+v", coverage)
		}
	}
	if states["missing"] != "unavailable" || len(report.Gaps) < 3 {
		t.Fatalf("missing root or unsupported fetch evidence: %+v %+v", report.Coverage, report.Gaps)
	}
	reordered, err := review("review", "trace", selector, "--client", second, "--client", missing, "--client", client, "--client", second)
	if err != nil || !reflect.DeepEqual(report.Services, reordered.Services) ||
		!reflect.DeepEqual(report.Gaps, reordered.Gaps) || !reflect.DeepEqual(report.Callers, reordered.Callers) ||
		!reflect.DeepEqual(report.Tests, reordered.Tests) || len(reordered.Coverage) != 4 {
		t.Fatalf("unstable evidence: %v", err)
	}
	excluded, err := review("--exclude-path", "checkout_test.go", "review", "trace", selector)
	if err != nil || len(excluded.Tests) != 1 || !strings.Contains(strings.Join(excluded.Coverage[0].Analysis.Skipped, ","), "checkout_test.go") {
		t.Fatalf("excluded test not disclosed: %+v, %v", excluded, err)
	}
	if _, err := review("review", "trace", "ProcessPayment"); err == nil ||
		!strings.Contains(err.Error(), "other/decoy.go") || !strings.Contains(err.Error(), "pay.go") {
		t.Fatalf("missing ambiguity candidates: %v", err)
	}
	if _, err := review("review", "trace", selector, "--client", backend); err == nil {
		t.Fatal("accepted backend as client")
	}
	traceFixture(t, backend, "other/routes.go", `package other
import "net/http"
func Other(w http.ResponseWriter, r *http.Request) {}
func Routes() { http.HandleFunc("POST /payments", Other) }
`)
	report, err = review("review", "trace", selector, "--client", client)
	if err != nil || len(report.Services) != 0 || len(report.UnresolvedJoins) < 1 ||
		len(report.UnresolvedJoins[0].Registrations) != 2 || !strings.Contains(report.UnresolvedJoins[0].Reason, "ambiguous") {
		t.Fatalf("duplicate registration not disclosed: %+v, %v", report, err)
	}
}

func traceFixture(t *testing.T, root, path, source string) {
	t.Helper()
	filename := filepath.Join(root, filepath.FromSlash(path))
	if err := os.MkdirAll(filepath.Dir(filename), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filename, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
}
