package retrieval

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/dotcommander/pan/internal/analyze"
)

func TestEvalAnchorRanks(t *testing.T) {
	t.Parallel()
	c := EvalCase{ExpectedPaths: []string{"owner.go"}, ExpectedAnchors: []EvalAnchor{{Path: "owner.go", Line: 42, Text: "\treturn true"}}}
	source := []TaskSource{{Lines: []SourceLine{{Number: 42, Text: "\treturn true"}}}}
	hit := TaskTarget{Path: "owner.go", Source: source}
	omitted := TaskTarget{Path: "owner.go", Symbols: []analyze.Symbol{{Name: "Owner", Location: analyze.Location{Line: 42}}}}
	other := TaskTarget{Path: "other.go", Source: source}
	tests := []struct {
		name               string
		targets            []TaskTarget
		fileRank, lineRank int
	}{
		{"rank five", []TaskTarget{{}, {}, {}, {}, hit}, 5, 5},
		{"rank six", []TaskTarget{{}, {}, {}, {}, {}, hit}, 0, 0},
		{"same line in another file", []TaskTarget{other, omitted}, 2, 0},
		{"excerpt omitted", []TaskTarget{omitted}, 1, 0},
		{"different whitespace", []TaskTarget{{Path: "owner.go", Source: []TaskSource{{Lines: []SourceLine{{Number: 42, Text: "return true"}}}}}}, 1, 0},
		{"different number", []TaskTarget{{Path: "owner.go", Source: []TaskSource{{Lines: []SourceLine{{Number: 41, Text: "\treturn true"}}}}}}, 1, 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			truncations := []analyze.Truncation{{Field: "targets[owner.go].source", Reason: "token budget"}}
			result := scoreEvalCase(c, TaskReport{Targets: tc.targets, Truncations: truncations})
			assertRank := func(name string, got *int, want int) {
				t.Helper()
				if got == nil && want != 0 || got != nil && (want == 0 || *got != want) {
					t.Errorf("%s = %v, want %d (zero denotes miss)", name, got, want)
				}
			}
			assertRank("file", result.TopFive.FileRank, tc.fileRank)
			assertRank("line", result.TopFive.LineRank, tc.lineRank)
			if !reflect.DeepEqual(result.Truncations, truncations) {
				t.Errorf("lost packet truncation: %+v", result.Truncations)
			}
		})
	}
}

func TestEvaluateAnchorValidation(t *testing.T) {
	t.Parallel()
	snap := analyze.Snapshot{Captured: map[string][]byte{"owner.go": []byte("package owner\r\n\treturn true\r\n")}}
	snap.Status.Snapshot = &analyze.SnapshotInfo{ID: "fixture"}
	for _, tc := range []struct {
		name, path, text string
		line             int
	}{
		{"stale text", "owner.go", "return true", 2},
		{"outside captured source", "owner.go", "x", 3},
		{"unaccepted path", "other.go", "x", 1},
		{"invalid line", "owner.go", "x", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			c := EvalCase{Schema: EvalCaseSchema, ID: "stale-case", SnapshotID: "fixture", Request: "owner", TokenBudget: 4096, ExpectedPaths: []string{"owner.go"}, ExpectedAnchors: []EvalAnchor{{Path: tc.path, Line: tc.line, Text: tc.text}}, Provenance: "source", Classification: "lexical"}
			_, err := Evaluate(snap, []EvalCase{c}, StructuralLexicalPolicy)
			if err == nil || !strings.Contains(err.Error(), c.ID) || !strings.Contains(err.Error(), tc.path+":") {
				t.Fatalf("expected case and anchor location, got %v", err)
			}
		})
	}
}

func TestEvalAnchoredAndLegacyReport(t *testing.T) {
	t.Parallel()
	path := "owner.go"
	snap := analyze.Snapshot{Files: []analyze.File{{Path: path, Language: "go"}}, Symbols: []analyze.Symbol{{Name: "Owner", Location: analyze.Location{Path: path, Line: 2}}}, Captured: map[string][]byte{path: []byte("package owner\r\nfunc Owner() {}\r\n")}}
	snap.Status.Snapshot = &analyze.SnapshotInfo{ID: "snapshot"}
	legacy := EvalCase{Schema: EvalCaseSchema, ID: "legacy", SnapshotID: "snapshot", Request: "Owner", TokenBudget: 4096, ExpectedPaths: []string{path}, Provenance: "test", Classification: "lexical"}
	report, err := Evaluate(snap, []EvalCase{legacy}, "")
	if err != nil {
		t.Fatal(err)
	}
	wire, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(wire), "top_five") || report.Cases[0].ReciprocalRank != 1 || report.Cases[0].NDCGAt10 != 1 || report.Aggregate.PromotionEligible {
		t.Fatalf("legacy report changed: %s", wire)
	}
	control := legacy
	control.ID = "control"
	control.ExpectedAnchors = []EvalAnchor{{Path: path, Line: 2, Text: "func Owner() {}"}}
	symptom := control
	symptom.ID, symptom.Classification = "symptom", "nonlexical"
	symptom.ExpectedAnchors = []EvalAnchor{{Path: path, Line: 1, Text: "package owner"}}
	report, err = Evaluate(snap, []EvalCase{legacy, control, symptom}, "")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]EvalHits{"lexical": {Cases: 1, FileHits: 1, LineHits: 1}, "nonlexical": {Cases: 1, FileHits: 1}}
	if !reflect.DeepEqual(report.Aggregate.TopFiveByClass, want) {
		t.Fatalf("hits = %+v, want %+v", report.Aggregate.TopFiveByClass, want)
	}
	wire, err = json.Marshal(report.Cases[2].TopFive)
	if err != nil || string(wire) != `{"file_rank":1,"line_rank":null}` {
		t.Fatalf("miss ranks = %s, err=%v", wire, err)
	}
}
