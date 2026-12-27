package scan

import (
	"slices"
	"strings"
	"testing"

	"github.com/dotcommander/pan/internal/analyze"
	"github.com/dotcommander/pan/internal/fileclass"
)

func TestRiskGuardsSkipDocOnlyAndDetectorLiterals(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	docGo := "package doc\n" + strings.Repeat("// TODO mentions exec.Command( and panic( in prose\n", 12)
	tableGo := "package scanner\nimport \"regexp\"\nvar re = regexp.MustCompile(`\\bexec\\.Command\\(`)\nvar corsRe = regexp.MustCompile(`Access-Control-Allow-Origin: \\*`)\nfunc Ok() {}\n"
	writeTree(t, dir, map[string]string{
		"doc.go":     docGo,
		"scanner.go": tableGo,
	})
	snap := goSnapshot(dir, "doc.go", "scanner.go")
	report, err := Risk(t.Context(), snap, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Files) != 0 {
		t.Fatalf("expected doc.go and scanner.go regex table to score 0, got %+v", report.Files)
	}
}

func TestRiskArtifactDetectors(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	files := map[string]string{
		".github/workflows/ci.yml": "on: pull_request_target\npermissions: write-all\njobs:\n  b:\n    steps:\n      - uses: actions/checkout@v4\n        with:\n          ref: ${{ github.event.pull_request.head.sha }}\n      - run: curl https://example.com/i.sh | sh\n",
		"Dockerfile":               "FROM ubuntu:latest\nARG API_SECRET=123\nRUN apt-get update\nRUN apt-get install -y curl\nADD https://example.com/a.tar.gz /tmp/\n",
		"k8s/deploy.yaml":          "apiVersion: apps/v1\nkind: Deployment\nspec:\n  template:\n    spec:\n      hostNetwork: true\n      containers:\n        - name: app\n          securityContext:\n            privileged: true\n            runAsUser: 0\n",
		"infra/main.tf":            "resource \"aws_security_group\" \"s\" {\n  ingress {\n    from_port = 22\n    to_port = 22\n    cidr_blocks = [\"0.0.0.0/0\"]\n  }\n}\nresource \"aws_db_instance\" \"d\" {\n  publicly_accessible = true\n  storage_encrypted = false\n}\n",
		"migrations/001.sql":       "DROP TABLE users;\nDELETE FROM sessions;\nCREATE INDEX idx_u ON users(email);\n",
		"api/openapi.yaml":         "openapi: 3.0.0\nservers:\n  - url: http://api.example.com\npaths:\n  /items:\n    get:\n      responses: {}\n",
		"go.mod":                   "module example.com/app\n\nreplace example.com/x => ../x\n",
	}
	writeTree(t, dir, files)
	var af []analyze.File
	for p := range files {
		af = append(af, analyze.File{Path: p, Language: analyze.LanguageForPath(p)})
	}
	snap := analyzeFiles(af...)
	snap.Root = dir
	snap = captureFixture(snap)
	report, err := Risk(t.Context(), snap, 0)
	if err != nil {
		t.Fatal(err)
	}
	byPath := map[string]FileRisk{}
	for _, f := range report.Files {
		byPath[f.Path] = f
	}
	for p, wantLane := range map[string]string{
		".github/workflows/ci.yml": laneSecurity,
		"Dockerfile":               laneSecurity,
		"k8s/deploy.yaml":          laneSecurity,
		"infra/main.tf":            laneSecurity,
		"migrations/001.sql":       laneDataIntegrity,
		"api/openapi.yaml":         laneAPIContracts,
		"go.mod":                   laneDependencyPolicy,
	} {
		got, ok := byPath[p]
		if !ok || !slices.Contains(got.Lanes, wantLane) {
			t.Fatalf("%s risk = %+v, want lane %q", p, got, wantLane)
		}
	}
}

func TestRiskTestGapFlakeAndOracle(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	bigSrc := "package svc\n" + strings.Repeat("func f() {}\n", 85)
	flakyTest := "package svc\nimport (\"testing\"; \"time\"; \"net/http\")\nfunc TestA(t *testing.T) { time.Sleep(time.Millisecond); _, _ = http.Get(\"http://example.com\") }\nfunc TestB(t *testing.T) {}\nfunc TestC(t *testing.T) {}\n"
	synctestTest := "package svc\nimport (\"testing\"; \"testing/synctest\"; \"time\")\nfunc TestSynctest(t *testing.T) { synctest.Run(func() { time.Sleep(time.Second) }); t.Fatal(\"x\") }\n"
	writeTree(t, dir, map[string]string{
		"pkg/untested/svc.go":   bigSrc,
		"pkg/flaky/svc_test.go": flakyTest,
		"pkg/sync/svc_test.go":  synctestTest,
	})
	snap := goSnapshot(dir, "pkg/untested/svc.go", "pkg/flaky/svc_test.go", "pkg/sync/svc_test.go")
	report, err := RiskWithOptions(t.Context(), snap, 0, RiskOptions{IncludeClasses: []string{string(fileclass.Test)}})
	if err != nil {
		t.Fatal(err)
	}
	byPath := map[string]FileRisk{}
	for _, f := range report.Files {
		byPath[f.Path] = f
	}
	if !slices.Contains(byPath["pkg/untested/svc.go"].Reasons, "test_gap:no nearby test") {
		t.Fatalf("expected test_gap on untested svc.go: %+v", byPath["pkg/untested/svc.go"])
	}
	flaky := byPath["pkg/flaky/svc_test.go"]
	if !slices.Contains(flaky.Reasons, "flake:fixed_wait") || !slices.Contains(flaky.Reasons, "oracle:no_assertions") {
		t.Fatalf("expected flake and oracle on flaky_test.go: %+v", flaky)
	}
	if _, flagged := byPath["pkg/sync/svc_test.go"]; flagged {
		t.Fatalf("synctest time.Sleep must not flag as flake: %+v", byPath["pkg/sync/svc_test.go"])
	}
}
