package htmlmap

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strings"
	"testing"

	"github.com/dotcommander/pan/internal/analyze"
	"github.com/dotcommander/pan/internal/codemap"
	"github.com/dotcommander/pan/internal/render"
)

func fixture() render.Envelope {
	selected := codemap.StructuredOutput{
		SchemaVersion: 2,
		Config:        codemap.StructuredConfig{MaxTokens: 42},
		Coverage:      codemap.ParseCoverage{FilesScanned: 4, FilesParsed: 2, ParseFailures: 1},
		Selection: codemap.OutputSelection{
			TotalFiles: 4, SelectedFiles: 2, OmittedFiles: 2,
			TotalSymbols: 5, SelectedSymbols: 3, OmittedSymbols: 2, OmittedReason: "token budget",
		},
		Files: []codemap.StructuredFile{{
			Path: `src/</ScRiPt><script>alert("x")</script>&.go`, Language: "go", DetailLevel: 0,
			Symbols: []codemap.StructuredSymbol{{Name: `</ScRiPt><script>alert("x")</script>&`, Kind: "func", Line: 3}},
		}},
	}
	return render.Envelope{
		Repository:  `repo & <unsafe>`,
		Analysis:    analyze.Status{Complete: false, Limits: []string{"max_files"}, SkippedCount: 1, Skipped: []string{"hidden (read-error)"}},
		Diagnostics: []analyze.Diagnostic{{Level: "warning", Message: "parse failed"}},
		Result: map[string]any{
			"artifact_schema_version": 1, "kind": "html-map", "map": selected,
			"graph": map[string]any{
				"schema_version": 1, "relation": "imports", "resolver": "pan-ranking-go-internal-imports",
				"supported_languages": []string{"go"}, "scope": "selected-files",
				"nodes": []any{map[string]any{"id": "go:src", "directory": "src", "language": "go", "package_names": []string{"main"}, "file_paths": []string{selected.Files[0].Path}}},
				"edges": []any{}, "omitted_targets": []any{map[string]any{"from": "go:src", "target_directory": "other", "reason": "target-not-selected", "evidence_files": []string{selected.Files[0].Path}}},
				"unsupported_files": []any{map[string]any{"path": "x.py", "reason": "dependency-resolution-unavailable"}},
			},
		},
	}
}

func TestRenderDeterministicSafeJSONAndCoverage(t *testing.T) {
	t.Parallel()
	envelope := fixture()
	first, err := Render(envelope)
	if err != nil {
		t.Fatal(err)
	}
	second, err := Render(envelope)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(first, second) {
		t.Fatal("same artifact produced different HTML")
	}
	body := string(first)
	for _, visible := range []string{
		"Analysis: incomplete", "Selected 2 of 4 files and 3 of 5 symbols",
		"Omitted: 2 files, 2 symbols", "Parser coverage: 2 of 4 scanned files parsed; 1 reported parse failures",
		"Analysis limits: max_files", "Skipped: 1", "Diagnostics: 1", "Go-only selected files",
		"1 resolved targets not selected", "1 files without dependency resolution", "repo &amp; &lt;unsafe&gt;",
	} {
		if !strings.Contains(body, visible) {
			t.Errorf("missing visible coverage %q", visible)
		}
	}
	if strings.Contains(body, `</ScRiPt><script>`) {
		t.Fatal("hostile repository string appeared as markup")
	}
	match := regexp.MustCompile(`(?s)<script type="application/json" id="pan-map-data">(.*?)</script>`).FindStringSubmatch(body)
	if len(match) != 2 {
		t.Fatal("missing embedded JSON")
	}
	var decoded struct {
		Repository string `json:"repository"`
		Result     struct {
			Map codemap.StructuredOutput `json:"map"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(match[1]), &decoded); err != nil {
		t.Fatalf("invalid embedded JSON: %v", err)
	}
	if decoded.Repository != envelope.Repository || decoded.Result.Map.Files[0].Symbols[0].Name != `</ScRiPt><script>alert("x")</script>&` {
		t.Fatal("embedded strings changed during escaping")
	}
	if decoded.Result.Map.Files[0].DetailLevel != 0 {
		t.Fatal("low-detail admitted file lost")
	}
	if strings.Contains(body, `<script src=`) || strings.Contains(body, `<link href=`) {
		t.Fatal("external resource reference in offline document")
	}
}

func TestRenderRejectsUnexpectedArtifact(t *testing.T) {
	t.Parallel()
	envelope := fixture()
	envelope.Result = map[string]any{"kind": "other", "artifact_schema_version": 1}
	if _, err := Render(envelope); err == nil {
		t.Fatal("accepted incompatible artifact")
	}
}
