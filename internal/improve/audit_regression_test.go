package improve

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/dotcommander/pan/internal/analyze"
	"github.com/dotcommander/pan/internal/config"
	"github.com/dotcommander/pan/internal/lsp"
	"github.com/dotcommander/pan/internal/scan"
)

func TestCheckedMutationScoreRejectsNaNAndInf(t *testing.T) {
	t.Parallel()
	for _, bad := range []float64{math.NaN(), math.Inf(1), math.Inf(-1), -0.1, 1.1} {
		if _, err := checkedMutationScore(bad); err == nil {
			t.Fatalf("expected error for mutation score %v", bad)
		}
	}
}

func TestProviderReaderExcludesSubtreesAndSymlinks(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "private"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "private", "keys.go"), []byte("package private\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "public.go"), []byte("package main\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "private", "keys.go"), filepath.Join(root, "alias.go")); err != nil {
		t.Skip(err)
	}
	reader, err := newProviderReader(root, []string{"private"}, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := reader.path("private/keys.go"); err == nil {
		t.Fatal("expected excluded directory descendant to be rejected")
	}
	if _, _, err := reader.path("alias.go"); err == nil {
		t.Fatal("expected symlink to excluded target to be rejected")
	}
	files, err := reader.files("")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if f == "private/keys.go" {
			t.Fatalf("excluded directory file leaked in files(): %v", files)
		}
	}
}

func TestProviderSnapshotAndAuditFilterDeniedAndExcludedPaths(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeFile(t, root, "public.go", "package main\nfunc Pub() {}\n")
	writeFile(t, root, "secrets.go", "package main\nconst key = \"x\"\n")
	writeFile(t, root, "auth/token.go", "package auth\n")
	writeFile(t, root, "private/keys.go", "package private\n")
	reader, err := newProviderReader(root, []string{"private"}, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	snap := analyze.Snapshot{
		Root: root,
		Files: []analyze.File{
			{Path: "public.go", Language: analyze.LanguageGo},
			{Path: "secrets.go", Language: analyze.LanguageGo},
			{Path: "auth/token.go", Language: analyze.LanguageGo},
			{Path: "private/keys.go", Language: analyze.LanguageGo},
		},
		Edges: []analyze.Edge{
			{
				From:       "Pub",
				To:         "key",
				Kind:       "calls",
				Confidence: analyze.ConfidenceConfirmed,
				Location:   analyze.Location{Path: "public.go", Line: 2},
				Target:     &analyze.Location{Path: "secrets.go", Line: 2},
			},
		},
		Captured: map[string][]byte{
			"public.go":       []byte("package main\n"),
			"secrets.go":      []byte("secret"),
			"auth/token.go":   []byte("token"),
			"private/keys.go": []byte("keys"),
		},
	}
	filtered := reader.filterSnapshot(snap)
	if len(filtered.Captured) != 1 || filtered.Captured["public.go"] == nil {
		t.Fatalf("filterSnapshot leaked captured entries: %v", filtered.Captured)
	}
	if len(filtered.Edges) != 1 || filtered.Edges[0].Target != nil || filtered.Edges[0].Confidence != analyze.ConfidenceLexical {
		t.Fatalf("filterSnapshot leaked denied edge target: %+v", filtered.Edges)
	}
	hygiene := filterProviderHygiene(scan.HygieneReport{
		UntrackedCode: []string{"public.go", "secrets.go", "private/keys.go"},
		IgnoredSource: []string{"auth/token.go", "public.go"},
		Issues: []scan.HygieneIssue{
			{ID: "untracked", Path: "secrets.go"},
			{ID: "untracked", Path: "private/keys.go"},
			{ID: "untracked", Path: "public.go"},
		},
	}, reader.exclude)
	if len(hygiene.UntrackedCode) != 1 || hygiene.UntrackedCode[0] != "public.go" ||
		len(hygiene.IgnoredSource) != 1 || hygiene.IgnoredSource[0] != "public.go" ||
		len(hygiene.Issues) != 1 || hygiene.Issues[0].Path != "public.go" {
		t.Fatalf("filterProviderHygiene leaked paths: %+v", hygiene)
	}
	changes := filterProviderChanges(scan.ChangesReport{
		TopFiles: []scan.FileChurn{{Path: "secrets.go", Commits: 2}, {Path: "private/keys.go", Commits: 1}, {Path: "public.go", Commits: 1}},
	}, reader.exclude)
	if len(changes.TopFiles) != 1 || changes.TopFiles[0].Path != "public.go" {
		t.Fatalf("filterProviderChanges leaked paths: %+v", changes)
	}
}

func TestProviderLSPFilterRedactsDeniedLocationsHoverAndDiagnostics(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	outside := t.TempDir()
	writeFile(t, root, "public.go", "package main\nfunc Pub() {}\n")
	writeFile(t, root, "secrets.go", "package main\nconst Secret = \"s\"\n")
	writeFile(t, root, "private/keys.go", "package private\n")
	writeFile(t, outside, "ext.go", "package ext\n")
	reader, err := newProviderReader(root, []string{"private"}, 1<<20)
	if err != nil {
		t.Fatal(err)
	}

	rules := config.Default().Lsp
	rules.Languages = []config.LspLanguage{{Language: "go", FileTypes: []string{".go"}, Servers: []string{"nonexistent-pan-lsp-bin"}}}
	svc := lsp.NewService(rules, reader.excludes())
	res, err := reader.runSanitizedLSP(context.Background(), svc, lsp.CapabilityDef, filepath.Join(root, "public.go"), "public.go", 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if res.File != "public.go" {
		t.Fatalf("runSanitizedLSP leaked host path in File: %q", res.File)
	}

	// Verify scrubDiagnosticOutput strips denied/excluded lines and relativizes public.go.
	diag := strings.Join([]string{
		filepath.Join(reader.root, "secrets.go") + ":2:1: leaked secret",
		filepath.Join(reader.root, "private/keys.go") + ":1:1: excluded diag",
		filepath.Join(reader.root, "public.go") + ":2:1: public warning",
		"public.go:2:1: mentions auth/token.go",
	}, "\n")
	scrubbed := reader.scrubDiagnosticOutput(diag)
	if scrubbed != "public.go:2:1: public warning" {
		t.Fatalf("scrubDiagnosticOutput = %q, want only public warning", scrubbed)
	}

	// Verify sanitizeLSPLocations drops denied, excluded, and outside paths and relativizes public.go.
	locs := reader.sanitizeLSPLocations([]lsp.ResultLocation{
		{Path: filepath.Join(reader.root, "secrets.go")},
		{Path: filepath.Join(reader.root, "private/keys.go")},
		{Path: filepath.Join(outside, "ext.go")},
		{Path: filepath.Join(reader.root, "public.go")},
	})
	if len(locs) != 1 || locs[0].Path != "public.go" {
		t.Fatalf("sanitizeLSPLocations = %+v, want [public.go]", locs)
	}

	if testing.Short() {
		return
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	wrapperDir := t.TempDir()
	wrapper := filepath.Join(wrapperDir, "fake-lsp")
	secretDef := filepath.Join(reader.root, "secrets.go")
	script := fmt.Sprintf("#!/bin/sh\nexec %q -test.run=^TestFakeLSPSanitizeHelper$ -- pan-fake-lsp %q\n", exe, secretDef)
	if err := os.WriteFile(wrapper, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	fakeRules := config.Default().Lsp
	fakeRules.Languages = []config.LspLanguage{{Language: "go", FileTypes: []string{".go"}, Servers: []string{wrapper}}}
	fakeSvc := lsp.NewService(fakeRules, reader.excludes())
	hoverRes, err := reader.runSanitizedLSP(context.Background(), fakeSvc, lsp.CapabilityHover, filepath.Join(root, "public.go"), "public.go", 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if hoverRes.Status != "ok" || hoverRes.Hover != nil {
		t.Fatalf("expected hover targeting secrets.go to be redacted, got %+v", hoverRes)
	}
	defRes, err := reader.runSanitizedLSP(context.Background(), fakeSvc, lsp.CapabilityDef, filepath.Join(root, "public.go"), "public.go", 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if defRes.Status != "ok" || len(defRes.Locations) != 1 || defRes.Locations[0].Path != "public.go" {
		t.Fatalf("expected definition locations filtered to [public.go], got %+v", defRes)
	}
}

func TestFakeLSPSanitizeHelper(t *testing.T) {
	t.Parallel()
	if len(os.Args) < 3 || os.Args[len(os.Args)-2] != "pan-fake-lsp" {
		return
	}
	secretPath := os.Args[len(os.Args)-1]
	publicPath := filepath.Join(filepath.Dir(secretPath), "public.go")
	br := bufio.NewReader(os.Stdin)
	for {
		cl := 0
		for {
			line, err := br.ReadString('\n')
			if err != nil {
				os.Exit(0)
			}
			line = strings.TrimSpace(line)
			if line == "" {
				break
			}
			if strings.HasPrefix(strings.ToLower(line), "content-length:") {
				cl, _ = strconv.Atoi(strings.TrimSpace(strings.SplitN(line, ":", 2)[1]))
			}
		}
		body := make([]byte, cl)
		if _, err := io.ReadFull(br, body); err != nil {
			os.Exit(0)
		}
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		_ = json.Unmarshal(body, &req)
		if req.Method == "exit" {
			os.Exit(0)
		}
		if len(req.ID) == 0 || string(req.ID) == "null" {
			continue
		}
		var result any
		switch req.Method {
		case "initialize":
			result = map[string]any{"capabilities": map[string]any{}}
		case "textDocument/hover":
			result = map[string]any{"contents": map[string]any{"kind": "plaintext", "value": "const Secret = \"topsecret\""}}
		case "textDocument/definition":
			result = []map[string]any{
				{"uri": lsp.PathToURI(secretPath), "range": map[string]any{}},
				{"uri": lsp.PathToURI(publicPath), "range": map[string]any{}},
			}
		}
		resp, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
		_, _ = fmt.Fprintf(os.Stdout, "Content-Length: %d\r\n\r\n%s", len(resp), resp)
	}
}

func TestPrepRejectsOverwritingBaselineTestsAndEnforcesTestIdentity(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	writeFile(t, dir, "demo_test.go", "package demo\n")
	existing := collectExistingTestFiles(dir)
	if !existing["demo_test.go"] {
		t.Fatalf("expected demo_test.go in baseline tests: %v", existing)
	}
	if err := ValidateTestChangesInRepo(dir, []string{"private"}, existing, []FileChange{{FilePath: "demo_test.go", NewContents: "package demo\n"}}); err == nil {
		t.Fatal("expected overwriting baseline test file to be rejected")
	}
	if err := ValidateTestChangesInRepo(dir, []string{"private"}, existing, []FileChange{{FilePath: "private/new_test.go", NewContents: "package private\n"}}); err == nil {
		t.Fatal("expected excluded test path to be rejected")
	}
	if err := ValidateTestChangesInRepo(dir, nil, existing, []FileChange{{FilePath: "secrets_test.go", NewContents: "package demo\n"}}); err == nil {
		t.Fatal("expected denied secret test path to be rejected")
	}
	if err := ValidateTestChangesInRepo(dir, nil, existing, []FileChange{
		{FilePath: "added_test.go", NewContents: "package demo\n"},
		{FilePath: "added_test.go", NewContents: "package demo\n"},
	}); err == nil {
		t.Fatal("expected duplicate test path to be rejected")
	}
	if err := ValidateTestChangesInRepo(dir, nil, existing, []FileChange{{FilePath: "added_test.go", NewContents: "package demo\n"}}); err != nil {
		t.Fatalf("expected new valid test file to pass: %v", err)
	}
	base := TestResult{TotalTests: 2, Tests: []string{"pkg/a\tTestA", "pkg/b\tTestB"}}
	if reason := prepIdentityReason(base, TestResult{TotalTests: 1, Tests: []string{"pkg/b\tTestB"}}, false); reason == "" {
		t.Fatal("expected full-suite missing test to be rejected")
	}
	if reason := prepIdentityReason(base, TestResult{TotalTests: 1, Tests: []string{"pkg/a\tTestA"}}, true); reason != "" {
		t.Fatalf("expected batched single-package test matching pkg/a to pass: %q", reason)
	}
	if reason := prepIdentityReason(TestResult{TotalTests: 2, Tests: []string{"pkg/a\tTestA", "pkg/a\tTestA2"}}, TestResult{TotalTests: 1, Tests: []string{"pkg/a\tTestA"}}, true); reason == "" {
		t.Fatal("expected batched missing test in same package to be rejected")
	}
}

func TestHistoryConcurrentAppendsAndToleratesTornTrailingEOF(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	h := NewHistory(HistoryPath(dir))
	padding := strings.Repeat("x", 4096)
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := range 8 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			errs <- h.Append(Record{RepoPath: fmt.Sprintf("/repo/%d", id), Reason: padding})
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent Append failed: %v", err)
		}
	}
	records, err := h.Load()
	if err != nil || len(records) != 8 {
		t.Fatalf("Load after concurrent appends = %d, %v", len(records), err)
	}
	f, err := os.OpenFile(h.Path(), os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	_, writeErr := f.WriteString(`{"schema":"pan.improve-history/v1","repo_path":"/torn`)
	_ = f.Close()
	if writeErr != nil {
		t.Fatal(writeErr)
	}
	records, err = h.Load()
	if err != nil || len(records) != 8 {
		t.Fatalf("Load with torn trailing EOF = %d, %v", len(records), err)
	}
}
