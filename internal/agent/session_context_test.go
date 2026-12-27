package agent

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dotcommander/pan/internal/analyze"
	"github.com/dotcommander/pan/internal/config"
	"github.com/dotcommander/pan/internal/review"
)

type mutatingReportBackend struct {
	*AgentServeState
	path    string
	changed []byte
	builds  int
}

func (b *mutatingReportBackend) AgentReport(ctx context.Context) (review.Document, error) {
	b.builds++
	doc, err := b.AgentServeState.AgentReport(ctx)
	if err != nil || b.builds != 1 {
		return doc, err
	}
	info, err := os.Stat(b.path)
	if err != nil {
		return review.Document{}, err
	}
	if err := os.WriteFile(b.path, b.changed, 0o600); err != nil {
		return review.Document{}, err
	}
	return doc, os.Chtimes(b.path, info.ModTime(), info.ModTime())
}

func TestAgentReportRefreshesAfterMutationBetweenRequests(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	path := filepath.Join(root, "fixture.go")
	original := []byte("package fixture\nfunc Main() {}\n")
	changed := []byte("package fixture\nfunc Mane() {}\n")
	if err := os.WriteFile(path, original, 0o600); err != nil {
		t.Fatal(err)
	}
	state := NewSession(analyze.Workspace{Config: config.Config{MaxFiles: 20, MaxFileBytes: 1024, MaxTotalBytes: 4096, MaxNodes: 20, MaxInstructions: 5, OutputBudget: 1024, CommandTimeout: time.Second}}, root)
	backend := &mutatingReportBackend{AgentServeState: state, path: path, changed: changed}
	input := `{"jsonrpc":"2.0","id":"one","method":"pan/report"}` + "\n" + `{"jsonrpc":"2.0","id":"two","method":"pan/report"}` + "\n"
	var output bytes.Buffer
	if err := RunServe(context.Background(), bufio.NewReader(strings.NewReader(input)), &output, backend); err != nil {
		t.Fatal(err)
	}
	if backend.builds != 2 || strings.Count(output.String(), `"result":`) != 2 {
		t.Fatalf("builds=%d responses=%q", backend.builds, output.String())
	}
	row := review.ReadItem{EvidenceID: "fixture", Path: "fixture.go"}
	packet, err := state.AgentContext(context.Background(), review.Document{ReportID: "report"}, []review.ReadItem{row}, 4096)
	if err != nil || len(packet.Targets) != 1 || len(packet.Targets[0].Components) == 0 || packet.Targets[0].Components[0].Text != string(changed) {
		t.Fatalf("context after serve refresh=%#v err=%v", packet, err)
	}
}

func TestAgentContextUsesCapturedSourceAndRefusesStaleTarget(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	path := filepath.Join(root, "fixture.go")
	if err := os.WriteFile(path, []byte("package fixture\nfunc Main() {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".env"), []byte("API_KEY=must-not-leak\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	state := NewSession(analyze.Workspace{Config: config.Config{MaxFiles: 20, MaxFileBytes: 1024, MaxTotalBytes: 4096, MaxNodes: 20, MaxInstructions: 5, OutputBudget: 1024, CommandTimeout: time.Second}}, root)
	if _, err := state.AgentStatus(context.Background()); err != nil {
		t.Fatal(err)
	}
	row := review.ReadItem{EvidenceID: "fixture", Path: "fixture.go", Why: []string{"fixture"}}
	doc := review.Document{Schema: review.DocumentSchema, ReportID: "report", ReadQueue: []review.ReadItem{row}}
	packet, err := state.AgentContext(context.Background(), doc, []review.ReadItem{row}, 4096)
	if err != nil {
		t.Fatal(err)
	}
	if packet.Schema != ContextSchema || len(packet.Targets) != 1 || len(packet.Targets[0].Components) == 0 || packet.Targets[0].Components[0].Text != "package fixture\nfunc Main() {}\n" || packet.Fingerprint == "" {
		t.Fatalf("packet = %#v", packet)
	}
	assertAgentContextBounds(t, state, doc, row)
	assertAgentContextRefresh(t, state, doc, row, path)
}

func assertAgentContextRefresh(t *testing.T, state *AgentServeState, doc review.Document, row review.ReadItem, path string) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	changed := []byte("package fixture\nfunc Mane() {}\n")
	if writeErr := os.WriteFile(path, changed, 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	if timeErr := os.Chtimes(path, info.ModTime(), info.ModTime()); timeErr != nil {
		t.Fatal(timeErr)
	}
	if verifyErr := state.AgentVerify(context.Background(), doc); !errors.Is(verifyErr, ErrStaleEvidence) {
		t.Fatalf("verify error = %v, want stale evidence", verifyErr)
	}
	if _, statusErr := state.AgentStatus(context.Background()); statusErr != nil {
		t.Fatalf("rebuild after changed source: %v", statusErr)
	}
	updated, err := state.AgentContext(context.Background(), doc, []review.ReadItem{row}, 4096)
	if err != nil || len(updated.Targets) != 1 || len(updated.Targets[0].Components) == 0 || updated.Targets[0].Components[0].Text != string(changed) {
		t.Fatalf("rebuilt context=%#v err=%v", updated, err)
	}
}

func assertAgentContextBounds(t *testing.T, state *AgentServeState, doc review.Document, row review.ReadItem) {
	t.Helper()
	secret := review.ReadItem{EvidenceID: "secret", Path: ".env"}
	redacted, err := state.AgentContext(context.Background(), doc, []review.ReadItem{secret}, 4096)
	if err != nil || len(redacted.Targets) != 1 || redacted.Targets[0].Resolution != "redacted" || len(redacted.Targets[0].Components) != 1 || redacted.Targets[0].Components[0].Text != RedactedSecretMarker {
		t.Fatalf("redacted packet=%#v err=%v", redacted, err)
	}
	if _, budgetErr := state.AgentContext(context.Background(), doc, []review.ReadItem{row}, 1); !errors.Is(budgetErr, ErrContextBudgetTooSmall) {
		t.Fatalf("small budget error = %v, want context budget too small", budgetErr)
	}
}

func TestAgentContextOmitsInlineSourceCredentials(t *testing.T) {
	t.Parallel()
	cases := []string{
		`package fixture; const value = "sk-` + strings.Repeat("a", 24) + `"`,
		`package fixture; func main() { password := "synthetic-value"; _ = password }`,
		`{"api_key": "synthetic-value"}`,
		`api_key: "synthetic-value"`,
		`Authorization: Bearer synthetic-value`,
		`-----BEGIN PRIVATE KEY-----`,
	}
	for _, content := range cases {
		root := t.TempDir()
		if err := os.WriteFile(filepath.Join(root, "main.go"), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		state := NewSession(analyze.Workspace{Config: config.Config{MaxFiles: 20, MaxFileBytes: 1024, MaxTotalBytes: 4096, MaxNodes: 20, MaxInstructions: 5, OutputBudget: 1024, CommandTimeout: time.Second}}, root)
		if _, err := state.AgentStatus(context.Background()); err != nil {
			t.Fatal(err)
		}
		packet, err := state.AgentContext(context.Background(), review.Document{ReportID: "report"}, []review.ReadItem{{Path: "main.go"}}, 4096)
		if err != nil || len(packet.Targets) != 1 || packet.Targets[0].Resolution != "redacted" || len(packet.Targets[0].Components) != 1 || packet.Targets[0].Components[0].Text != RedactedSecretMarker {
			t.Fatalf("inline credential was not atomically redacted: packet=%#v err=%v", packet, err)
		}
		if _, retained := state.sources["main.go"]; retained {
			t.Fatal("credential source retained in session capture")
		}
	}
}

func TestAgentContextSlicesGoDeclarationAndFitsNeighbors(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	src := "package app\nimport \"os\"\nfunc Helper() {}\n\n// Dangerous runs a command.\nfunc Dangerous() {\n\tos.WriteFile(\"x\", nil, 0o600)\n}\n"
	testSrc := "package app\nfunc TestDangerous() {}\n"
	if err := os.WriteFile(filepath.Join(root, "app.go"), []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "app_test.go"), []byte(testSrc), 0o600); err != nil {
		t.Fatal(err)
	}
	state := NewSession(analyze.Workspace{Config: config.Config{MaxFiles: 20, MaxFileBytes: 4096, MaxTotalBytes: 16384, MaxNodes: 50, MaxInstructions: 5, OutputBudget: 4096, CommandTimeout: time.Second}}, root)
	if _, err := state.AgentStatus(context.Background()); err != nil {
		t.Fatal(err)
	}
	row := review.ReadItem{EvidenceID: "sha256:" + strings.Repeat("1", 64), Path: "app.go", Score: 25, Lane: review.LaneKept, Why: []string{"risk:data-integrity", "churn:3 commits in last 30 days"}}
	packet, err := state.AgentContext(context.Background(), review.Document{ReportID: "report"}, []review.ReadItem{row}, 8192)
	if err != nil {
		t.Fatal(err)
	}
	if len(packet.Targets) != 1 || packet.Targets[0].Resolution != "go_declaration" {
		t.Fatalf("expected go_declaration resolution, got %+v", packet.Targets)
	}
	text := packet.Targets[0].Components[0].Text
	if !strings.Contains(text, "func Dangerous()") || strings.Contains(text, "func Helper()") {
		t.Fatalf("expected enclosing declaration only, got %q", text)
	}
	if len(packet.Targets[0].Components) < 2 || packet.Targets[0].Components[1].Kind != "test" {
		t.Fatalf("expected sibling test component, got %+v", packet.Targets[0].Components)
	}
}

func TestAgentContextHandlesUncapturedHygieneRowAndRejectsMissingNonHygiene(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "app.go"), []byte("package app\nfunc Ok() {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	state := NewSession(analyze.Workspace{Config: config.Config{MaxFiles: 20, MaxFileBytes: 4096, MaxTotalBytes: 16384, MaxNodes: 50, MaxInstructions: 5, OutputBudget: 4096, CommandTimeout: time.Second}}, root)
	if _, err := state.AgentStatus(context.Background()); err != nil {
		t.Fatal(err)
	}
	doc := review.Document{Schema: review.DocumentSchema, ReportID: "report"}

	hygieneRow := review.ReadItem{
		EvidenceID: "sha256:" + strings.Repeat("a", 64),
		Path:       "ignored_local.go",
		Lane:       review.LaneAlternate,
		Why:        []string{"hygiene:ignored_source_file"},
	}
	packet, err := state.AgentContext(context.Background(), doc, []review.ReadItem{hygieneRow}, 4096)
	if err != nil {
		t.Fatalf("expected uncaptured hygiene row to succeed, got %v", err)
	}
	if len(packet.Targets) != 1 || packet.Targets[0].Resolution != "not_captured" {
		t.Fatalf("targets = %+v, want resolution not_captured", packet.Targets)
	}
	if !strings.Contains(strings.Join(packet.Omissions, ","), ":source:not_captured") {
		t.Fatalf("omissions = %v, want source:not_captured marker", packet.Omissions)
	}

	missingRow := review.ReadItem{
		EvidenceID: "sha256:" + strings.Repeat("b", 64),
		Path:       "gone.go",
		Lane:       review.LaneKept,
		Why:        []string{"risk:coupling"},
	}
	if _, err := state.AgentContext(context.Background(), doc, []review.ReadItem{missingRow}, 4096); !errors.Is(err, ErrStaleEvidence) {
		t.Fatalf("missing non-hygiene row err = %v, want ErrStaleEvidence", err)
	}
}

func TestAgentContextReservesBudgetForSubsequentOmissions(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	pad := "// " + strings.Repeat("x", 1800) + "\n"
	files := map[string]string{
		"main.go":       "package app\nimport \"example.com/app/dep\"\nfunc Target() { dep.One(); dep.Two() }\n" + pad,
		"main_test.go":  "package app\nfunc TestTarget() {}\n" + pad,
		"other_test.go": "package app\nfunc TestOther() {}\n" + pad,
		"README.md":     "# app\n" + pad,
		"go.mod":        "module example.com/app\n\ngo 1.25\n",
		"dep/dep.go":    "package dep\nfunc One() {}\nfunc Two() {}\n" + pad,
	}
	for rel, content := range files {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	state := NewSession(analyze.Workspace{Config: config.Config{MaxFiles: 50, MaxFileBytes: 16384, MaxTotalBytes: 65536, MaxNodes: 100, MaxInstructions: 5, OutputBudget: 4096, CommandTimeout: time.Second}}, root)
	if _, err := state.AgentStatus(context.Background()); err != nil {
		t.Fatal(err)
	}
	row := review.ReadItem{
		EvidenceID: "sha256:" + strings.Repeat("c", 64),
		Path:       "main.go",
		Score:      50,
		Lane:       review.LaneKept,
		Why:        []string{"risk:coupling"},
	}
	doc := review.Document{Schema: review.DocumentSchema, ReportID: "report"}
	for _, budget := range []int{4096, 8192} {
		packet, err := state.AgentContext(context.Background(), doc, []review.ReadItem{row}, budget)
		if err != nil {
			t.Fatalf("budget %d failed: %v", budget, err)
		}
		if packet.UsedBytes > budget {
			t.Fatalf("budget %d exceeded: used %d", budget, packet.UsedBytes)
		}
		if len(packet.Omissions) == 0 {
			t.Fatalf("budget %d expected omissions when neighbors cannot fit", budget)
		}
	}
	if _, err := state.AgentContext(context.Background(), doc, []review.ReadItem{row}, 1); !errors.Is(err, ErrContextBudgetTooSmall) {
		t.Fatalf("budget 1 err = %v, want ErrContextBudgetTooSmall", err)
	}
}
