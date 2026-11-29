package codemap

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/dotcommander/pan/internal/analyze"
	"github.com/dotcommander/pan/internal/ranking"
)

func TestBuildArtifactSelectionParityAndResolvedGraph(t *testing.T) {
	t.Parallel()
	paths := []string{"a/a.go", "a/alt.go", "b/b.go", "e/e.py", "c/c.go"}
	snap := analyze.Snapshot{Root: "/repo"}
	ranked := make([]ranking.RankedFile, 0, len(paths))
	for _, name := range paths {
		language := analyze.LanguageGo
		if strings.HasSuffix(name, ".py") {
			language = analyze.LanguagePython
		}
		symbol := analyze.Symbol{Name: "Symbol", Kind: "function", Exported: true, Doc: strings.Repeat("documented ", 30), Location: analyze.Location{Path: name, Line: 2}}
		snap.Files = append(snap.Files, analyze.File{Path: name, Language: language})
		ranked = append(ranked, ranking.RankedFile{Path: name, Language: language, Package: strings.Split(name, "/")[0], Symbols: []analyze.Symbol{symbol}})
	}
	ranked[1].Package = "alternate"
	ranked[0].InternalImports = []string{"b", "c", "b"}
	ranked[1].InternalImports = []string{"b", "c"}
	ranked[2].InternalImports = []string{"a"}
	original := slices.Clone(ranked)
	opts := Options{Tokens: 55, Intent: "symbols"}
	got := BuildArtifact(snap, ranked, opts)
	wantMap := BuildStructured(snap, ranked, opts)
	if !reflect.DeepEqual(got.Map, wantMap) {
		t.Fatalf("artifact map differs from structured selection: got %#v; want %#v", got.Map, wantMap)
	}
	if !reflect.DeepEqual(ranked, original) {
		t.Fatal("artifact builder mutated ranked inputs")
	}
	if got.ArtifactSchemaVersion != 1 || got.Kind != "html-map" || got.Graph.SchemaVersion != 1 ||
		got.Graph.Relation != "imports" || got.Graph.Resolver != "pan-ranking-go-internal-imports" ||
		got.Graph.Scope != "selected-files" || !slices.Equal(got.Graph.SupportedLanguages, []string{"go"}) {
		t.Fatalf("artifact identity = %#v", got)
	}
	if got.Map.Selection.SelectedFiles != 4 || got.Map.Selection.OmittedFiles != 1 || got.Map.Files[3].Path != "e/e.py" {
		t.Fatalf("selected files = %#v", got.Map.Selection)
	}
	lowDetail := false
	for _, file := range got.Map.Files {
		if file.DetailLevel < 2 && len(file.Symbols) == 1 {
			lowDetail = true
		}
	}
	if !lowDetail {
		t.Fatal("admitted low-detail files must retain their symbols")
	}
	graph := got.Graph
	if len(graph.Nodes) != 3 || len(graph.Edges) != 2 || len(graph.OmittedTargets) != 1 || len(graph.UnsupportedFiles) != 1 {
		t.Fatalf("graph accounting = %#v", graph)
	}
	a, b := artifactNodeID("go", "a"), artifactNodeID("go", "b")
	if !slices.ContainsFunc(graph.Nodes, func(node ArtifactNode) bool {
		return node.ID == a && slices.Equal(node.FilePaths, []string{"a/a.go", "a/alt.go"}) && slices.Equal(node.PackageNames, []string{"a", "alternate"})
	}) {
		t.Fatalf("mixed-package group absent: %#v", graph.Nodes)
	}
	foundForward, foundReverse := false, false
	for _, edge := range graph.Edges {
		foundForward = foundForward || edge.From == a && edge.To == b && slices.Equal(edge.EvidenceFiles, []string{"a/a.go", "a/alt.go"})
		foundReverse = foundReverse || edge.From == b && edge.To == a && slices.Equal(edge.EvidenceFiles, []string{"b/b.go"})
	}
	if !foundForward || !foundReverse {
		t.Fatalf("deduplicated edges absent: %#v", graph.Edges)
	}
	omitted := graph.OmittedTargets[0]
	if omitted.From != a || omitted.TargetDirectory != "c" || omitted.Reason != "target-not-selected" ||
		!slices.Equal(omitted.EvidenceFiles, []string{"a/a.go", "a/alt.go"}) {
		t.Fatalf("omitted target = %#v", omitted)
	}
	if graph.UnsupportedFiles[0] != (ArtifactUnsupported{Path: "e/e.py", Reason: "dependency-resolution-unavailable"}) {
		t.Fatalf("unsupported file = %#v", graph.UnsupportedFiles)
	}
}

func TestBuildArtifactGraphCanonicalAndCollisionFreeIDs(t *testing.T) {
	t.Parallel()
	snap := analyze.Snapshot{Root: "/repo", Files: []analyze.File{
		{Path: "a:b/x.go", Language: "go"}, {Path: "a/y.go", Language: "go"},
		{Path: "z/w.py", Language: "python"},
	}}
	ranked := []ranking.RankedFile{
		{Path: "a:b/x.go", Language: "go", InternalImports: []string{"a", "a"}},
		{Path: "a/y.go", Language: "go"},
		{Path: "z/w.py", Language: "python"},
	}
	first := BuildArtifact(snap, ranked, Options{}).Graph
	ranked[0].InternalImports = []string{"a"}
	second := BuildArtifact(snap, ranked, Options{}).Graph
	a, err := json.Marshal(first)
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(second)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(a, b) {
		t.Fatalf("permuted duplicate evidence changed graph: %s vs %s", a, b)
	}
	if artifactNodeID("go", "a:b") == artifactNodeID("go:a", "b") || artifactNodeID("go", ".") == artifactNodeID("go", "") {
		t.Fatal("node IDs must encode both components unambiguously")
	}
}
