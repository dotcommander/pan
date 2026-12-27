package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/dotcommander/pan/internal/analyze"
	"github.com/dotcommander/pan/internal/cli"
	"github.com/dotcommander/pan/internal/config"
	"github.com/dotcommander/pan/internal/retrieval"
)

func TestReviewTraceIntentRanksBeforeDisplayCap(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	traceFixture(t, root, "go.mod", "module example.test/outer\n")
	traceFixture(t, root, "nested/go.mod", "module example.test/inner\n")
	traceFixture(t, root, "nested/pkg/service.go", "package pkg\nfunc Build() int { return 1 }\n")
	var smoke strings.Builder
	smoke.WriteString("package pkg\nimport \"testing\"\n")
	for i := range 11 {
		fmt.Fprintf(&smoke, "func TestSmoke%d(t *testing.T) { Build() }\n", i)
	}
	traceFixture(t, root, "nested/pkg/a_test.go", smoke.String())
	traceFixture(t, root, "nested/pkg/z_test.go", `package pkg
import "testing"
func buildCallTargets() int { return Build() }
func TestOutput(t *testing.T) {
 if callTargets := buildCallTargets(); callTargets != 1 {
  t.Fatalf("unexpected result")
 }
}
func TestOtherOutput(t *testing.T) {
 if callTargets := buildCallTargets(); callTargets != 1 { t.Fatal("unexpected result") }
}
// Call targets should never make this direct smoke test outrank an assertion.
func BenchmarkCallTargets(b *testing.B) { Build() }
`)
	const intent = "  change how call targets are recorded  "
	report := traceIntentJSON(t, root, "Build", intent)
	rec := report.TestRecommendation
	if rec == nil || rec.Kind != "recommended" || rec.Test == nil || rec.Test.Kind != "linked_test" ||
		rec.Test.Symbol.Name != "TestOutput" || rec.Evidence.Line != 5 || len(rec.Test.Path) != 2 || len(report.Tests) != 10 {
		t.Fatalf("intent recommendation = %+v, tests = %d", rec, len(report.Tests))
	}
	wantArgs := []string{"go", "test", "./pkg", "-run", "^TestOutput$", "-count=1"}
	if !reflect.DeepEqual(rec.CommandArgs, wantArgs) || filepath.Base(rec.WorkingDirectory) != "nested" ||
		rec.Command != "go test ./pkg -run '^TestOutput$' -count=1" {
		t.Fatalf("test command = %+v", rec)
	}
	var out bytes.Buffer
	if err := cli.Run(context.Background(), []string{"--repo", root, "review", "trace", "Build", "--intent", intent}, traceIntentDeps(&out)); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out.String(), "Recommended test: TestOutput") || !strings.Contains(out.String(), rec.Command+"\n") ||
		!strings.Contains(out.String(), "First test (direct): TestSmoke0") {
		t.Fatalf("compact intent result = %s", out.String())
	}
	smokeRec := traceIntentJSON(t, root, "Build", "octopus").TestRecommendation
	if smokeRec == nil || smokeRec.Kind != "smoke_test_candidate" || smokeRec.Test.Symbol.Name != "TestSmoke0" ||
		*smokeRec.Evidence != smokeRec.Test.Path[0].Site {
		t.Fatalf("smoke-test recommendation = %+v", smokeRec)
	}
	if blank := traceIntentJSON(t, root, "Build", "\t "); blank.TestRecommendation != nil || !reflect.DeepEqual(blank.Tests, report.Tests) {
		t.Fatalf("blank intent changed trace test list: %+v", blank)
	}

	out.Reset()
	deps := traceIntentDeps(&out)
	rpc := func(id int, params any) string {
		t.Helper()
		message, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": "review/trace", "params": params})
		if err != nil {
			t.Fatal(err)
		}
		return string(message) + "\n"
	}
	oversized := strings.Repeat("é", 257)
	deps.In = strings.NewReader(rpc(1, map[string]any{"selector": "Build", "intent": intent}) +
		rpc(2, map[string]any{"selector": "Build", "intent": oversized}) +
		rpc(3, map[string]any{"selector": "Build", "intent": nil}))
	if err := cli.Run(context.Background(), []string{"--repo", root, "agent", "serve"}, deps); err != nil {
		t.Fatal(err)
	}
	decoder := json.NewDecoder(&out)
	var response struct{ Result retrieval.TraceFirstRead }
	if err := decoder.Decode(&response); err != nil || !reflect.DeepEqual(response.Result.TestRecommendation, rec) {
		t.Fatalf("RPC recommendation = %+v, %v", response.Result.TestRecommendation, err)
	}
	for range 2 {
		var invalid struct{ Error struct{ Code int } }
		if err := decoder.Decode(&invalid); err != nil || invalid.Error.Code != -32602 {
			t.Fatalf("invalid RPC response = %+v, %v", invalid, err)
		}
	}
	if err := cli.Run(context.Background(), []string{"--repo", root, "review", "trace", "Build", "--intent", oversized}, traceIntentDeps(&out)); err == nil ||
		!strings.Contains(err.Error(), "512 bytes") {
		t.Fatalf("oversized CLI intent error = %v", err)
	}
}

func TestReviewTraceIntentUsesStableNamedStringTables(t *testing.T) {
	t.Parallel()
	for _, scenario := range []struct {
		name      string
		before    string
		wantTest  string
		wantKind  string
		checkLine int
	}{
		{"literal", "", "TestClassification", "direct_test", 12},
		{"modified", `paths[0] = "ordinary.go"`, "TestAudit", "linked_test", 4},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			root := t.TempDir()
			traceFixture(t, root, "go.mod", "module example.test/pkg\n")
			traceFixture(t, root, "paths.go", `package pkg
func isTestPath(path string) bool { return path != "" }
func auditCommand() string {
 if isTestPath("app.go") { return "go test ./..." }
 return ""
}
`)
			traceFixture(t, root, "paths_test.go", fmt.Sprintf(`package pkg
import "testing"
func TestAudit(t *testing.T) {
 if auditCommand() != "go test ./..." {
  t.Fatal("missing audit command")
 }
}
func TestClassification(t *testing.T) {
 paths := []string{"app_test.go", "src/index.test.ts", "src/page.spec.tsx"}
 %s
 for _, name := range paths {
  if !isTestPath(name) {
   t.Errorf("unexpected classification for %%q", name)
  }
 }
}
`, scenario.before))
			report := traceIntentJSON(t, root, "isTestPath", "recognize .test and .spec suffixes in JS/TS while preserving Go test detection")
			rec := report.TestRecommendation
			if rec == nil || rec.Kind != "recommended" || rec.Test == nil ||
				rec.Test.Symbol.Name != scenario.wantTest || rec.Test.Kind != scenario.wantKind ||
				rec.Evidence == nil || rec.Evidence.Path != "paths_test.go" || rec.Evidence.Line != scenario.checkLine {
				t.Fatalf("intent recommendation = %+v, tests = %+v", rec, report.Tests)
			}
		})
	}
}

func TestReviewTraceIntentKongDispatch(t *testing.T) {
	t.Parallel()
	for _, scenario := range []struct {
		name, args, fields string
		want               bool
	}{
		{name: "literal route", args: `"--repo", tempDir(), "--verbose", "context", "find", "target"`, want: true},
		{name: "computed route", args: `"--repo", tempDir(), "context", leaf(), "target"`},
		{name: "ambiguous route", args: `"context", "find", "target"`, fields: "\n Other FindCmd `cmd:\"\" name:\"find\"`"},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			root := t.TempDir()
			traceFixture(t, root, "go.mod", "module example.test/kongcli\n")
			traceFixture(t, root, "main.go", `package main
import k "github.com/alecthomas/kong"
type CLI struct {
 Repo string
 Verbose bool
 Context ContextCmd `+"\x60cmd:\x22\x22\x60"+`
}
type ContextCmd struct { Find FindCmd `+"\x60cmd:\x22\x22\x60"+scenario.fields+` }
type FindCmd struct { Query string `+"\x60arg:\x22\x22\x60"+` }
func (*FindCmd) Run() error { return nil }
func execute(args []string) error {
 model := &CLI{}
 parser, err := k.New(model)
 if err != nil { return err }
 parsed, err := parser.Parse(args)
 if err != nil { return err }
 return parsed.Run()
}
`)
			traceFixture(t, root, "cli_test.go", `package main
import "testing"
func tempDir() string { return "" }
func leaf() string { return "find" }
func invoke(t *testing.T, args []string) error { err := execute(args); if err != nil { t.Log(args) }; return err }
func TestFindRoute(t *testing.T) {
 if err := invoke(t, []string{`+scenario.args+`}); err != nil { t.Fatal(err) }
}
`)
			report := traceIntentJSON(t, root, "file:main.go:Run", "find route")
			rec := report.TestRecommendation
			if !scenario.want {
				if rec == nil || rec.Kind != "coverage_gap" || rec.Test != nil || rec.Command != "" {
					t.Fatalf("unsupported command route = %+v", rec)
				}
				for _, gap := range report.Gaps {
					if gap.Site.Path == "cli_test.go" && gap.Site.Line == 7 && strings.Contains(gap.Reason, "Kong") {
						return
					}
				}
				t.Fatalf("missing dispatch coverage gap: %+v", report.Gaps)
			}
			if rec == nil || rec.Test == nil || rec.Test.Kind != "cli_dispatch_test" || rec.Test.Symbol.Name != "TestFindRoute" {
				t.Fatalf("dispatch recommendation = %+v, gaps = %+v", rec, report.Gaps)
			}
			hops := rec.Test.Path
			if len(hops) != 3 || hops[0].Site.Line != 7 || hops[2].Kind != "kong_dispatch" || hops[2].Destination.Line != 10 {
				t.Fatalf("dispatch witness = %+v", hops)
			}
		})
	}
}

func traceIntentJSON(t *testing.T, root, selector, intent string) retrieval.TraceReport {
	t.Helper()
	var out bytes.Buffer
	args := []string{"--repo", root, "--format", "json", "review", "trace", selector, "--intent", intent}
	if err := cli.Run(context.Background(), args, traceIntentDeps(&out)); err != nil {
		t.Fatal(err)
	}
	var envelope struct{ Result retrieval.TraceReport }
	if err := json.Unmarshal(out.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	return envelope.Result
}

func traceIntentDeps(out io.Writer) cli.Deps {
	cfg := config.Config{MaxFiles: 100, MaxFileBytes: 4096, MaxTotalBytes: 16384, MaxNodes: 500, OutputBudget: 1024, CommandTimeout: time.Second}
	return cli.Deps{Workspace: analyze.Workspace{Config: cfg}, Out: out}
}
