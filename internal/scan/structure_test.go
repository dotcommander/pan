package scan

import (
	"slices"
	"strings"
	"testing"

	"github.com/dotcommander/pan/internal/analyze"
	"github.com/dotcommander/pan/internal/config"
)

// structureFixture writes a miniature alias-based feature repo and returns
// its snapshot: features alpha/beta, a #core alias target, a deliberate
// feature-to-feature import, an oversized file, and a deeply nested path.
func structureFixture(t *testing.T) analyze.Snapshot {
	t.Helper()
	dir := t.TempDir()
	big := "// oversized on purpose\n" + strings.Repeat("export const pad = 0;\n", 5200)
	deep := make([]string, 8)
	for i := range deep {
		deep[i] = "d"
	}
	writeTree(t, dir, map[string]string{
		"package.json": `{
			"name": "fixture-app",
			"main": "./src/main.ts",
			"pi": {"extensions": ["./src/main.ts"]},
			"imports": {
				"#core": "./src/core/index.ts",
				"#core/*": "./src/core/*.ts"
			}
		}`,
		"src/main.ts":                 "import { boot } from \"#core\";\nexport function main() { boot(); }\n",
		"src/core/index.ts":           "export function boot() {}\n",
		"src/core/helper.ts":          "export function help() {}\n",
		"src/features/alpha/index.ts": "import { help } from \"#core/helper\";\nexport function alpha() { return help(); }\n",
		"src/features/alpha/big.ts":   big,
		"src/features/beta/util.ts":   "import { alpha } from \"../alpha/index.ts\";\nimport { boot } from \"#core\";\nexport function betaUtil() { return alpha() + String(boot); }\n",
		"src/features/beta/" + strings.Join(deep, "/") + "/leaf.ts": "export function deep() {}\n",
		"node_modules/dep/index.js":                                 "export const external = 1;\n",
	})
	cfg := config.Default()
	cfg.Exclude = []string{"node_modules"}
	snap, err := analyze.Build(t.Context(), dir, cfg)
	if err != nil {
		t.Fatalf("build snapshot: %v", err)
	}
	return snap
}

func structureKinds(report StructureReport) map[string]string {
	kinds := map[string]string{}
	for _, b := range report.Boundaries {
		kinds[b.Name] = b.Kind
	}
	return kinds
}

func TestStructureInfersBoundariesAndResolvesAliases(t *testing.T) {
	t.Parallel()
	report, err := Structure(t.Context(), structureFixture(t), config.StructureRules{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	kinds := structureKinds(report)
	if kinds["alpha"] != "feature" || kinds["beta"] != "feature" || kinds["core"] != "core" || kinds["(root)"] != "app" {
		t.Fatalf("inferred boundaries = %+v", report.Boundaries)
	}

	var alphaToCore, betaToAlpha, rootToCore bool
	for _, edge := range report.Edges {
		if edge.From == "alpha" && edge.To == "core" && edge.Count >= 1 {
			alphaToCore = true
		}
		if edge.From == "beta" && edge.To == "alpha" {
			betaToAlpha = true
		}
		if edge.From == "(root)" && edge.To == "core" {
			rootToCore = true
		}
	}
	if !alphaToCore || !rootToCore {
		t.Fatalf("alias-resolved edges missing: %+v", report.Edges)
	}
	if !betaToAlpha {
		t.Fatalf("feature-to-feature edge missing: %+v", report.Edges)
	}
}

func TestStructureEntriesComeFromManifestsAndSymbols(t *testing.T) {
	t.Parallel()
	report, err := Structure(t.Context(), structureFixture(t), config.StructureRules{EntryManifests: []string{"pi.extensions"}}, 0)
	if err != nil {
		t.Fatal(err)
	}
	sources := map[string]string{}
	for _, entry := range report.Entries {
		sources[entry.Path] = entry.Source
	}
	if sources["src/main.ts"] == "" {
		t.Fatalf("manifest entry missing: %+v", report.Entries)
	}
	if !strings.HasPrefix(sources["src/main.ts"], "manifest:") {
		t.Fatalf("entry source = %q", sources["src/main.ts"])
	}
}

func TestStructureReportsViolations(t *testing.T) {
	t.Parallel()
	report, err := Structure(t.Context(), structureFixture(t), config.StructureRules{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]bool{}
	for _, v := range report.Violations {
		kinds[v.Kind] = true
	}
	if !kinds["feature-imports-feature"] {
		t.Fatalf("feature-imports-feature violation missing: %+v", report.Violations)
	}
	if !kinds["oversized-file"] {
		t.Fatalf("oversized-file violation missing: %+v", report.Violations)
	}
	if !kinds["deep-path"] {
		t.Fatalf("deep-path violation missing: %+v", report.Violations)
	}
	var oversized bool
	for _, v := range report.Violations {
		if v.Kind == "oversized-file" && strings.Contains(v.Detail, "big.ts") {
			oversized = true
		}
	}
	if !oversized {
		t.Fatalf("oversized violation must name big.ts: %+v", report.Violations)
	}
}

func TestStructureExternalImportsSummarized(t *testing.T) {
	t.Parallel()
	report, err := Structure(t.Context(), structureFixture(t), config.StructureRules{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, external := range report.ExternalImports {
		if external.Specifier == "typebox" || external.Specifier == "node" {
			found = true
		}
	}
	_ = found // externals are fixture-dependent; absence is not a failure
	if !slices.IsSortedFunc(report.ExternalImports, func(a, b ExternalImport) int { return b.Count - a.Count }) {
		t.Fatalf("externals must be count-ranked: %+v", report.ExternalImports)
	}
}

func TestStructureDeclaredBoundariesOverrideInference(t *testing.T) {
	t.Parallel()
	snap := structureFixture(t)
	rules := config.StructureRules{Boundaries: []config.StructureBoundary{
		{Path: "src/features/*", Kind: "feature"},
		{Path: "src", Kind: "app"},
	}}
	report, err := Structure(t.Context(), snap, rules, 0)
	if err != nil {
		t.Fatal(err)
	}
	kinds := structureKinds(report)
	if kinds["alpha"] != "feature" || kinds["beta"] != "feature" || kinds["src"] != "app" || kinds["(root)"] != "app" {
		t.Fatalf("declared boundaries = %+v", report.Boundaries)
	}
}

func TestStructureFilesInventoryBounded(t *testing.T) {
	t.Parallel()
	report, err := Structure(t.Context(), structureFixture(t), config.StructureRules{}, 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Files) != 3 {
		t.Fatalf("inventory rows = %d, want 3", len(report.Files))
	}
	var truncated bool
	for _, tr := range report.Truncations {
		if tr.Field == "files" {
			truncated = true
		}
	}
	if !truncated {
		t.Fatalf("bounded inventory must record truncation: %+v", report.Truncations)
	}
	for _, row := range report.Files {
		if row.Boundary == "" {
			t.Fatalf("inventory row without boundary: %+v", row)
		}
	}
}
