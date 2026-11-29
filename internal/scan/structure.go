package scan

import (
	"context"
	"encoding/json"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/dotcommander/pan/internal/analyze"
	"github.com/dotcommander/pan/internal/config"
	"github.com/dotcommander/pan/internal/graph"
)

// Structure bounds keep the report LLM-readable regardless of repository
// shape; totals survive through Truncations.
const (
	structureDefaultLimit  = 200
	structureMaxEdges      = 200
	structureMaxExamples   = 8
	structureMaxExternal   = 25
	structureMaxViolations = 100
	structureMaxDeep       = 25
	structureOversizedByte = 100_000
	structureDeepSegments  = 6
)

// StructureReport is the deterministic architectural overview for
// restructure review: entry points, boundary map, resolved cross-boundary
// dependency edges, external dependency summary, violations, and a bounded
// per-file inventory with public-surface counts.
type StructureReport struct {
	SchemaVersion   string                        `json:"schema_version"`
	Entries         []StructureEntry              `json:"entries"`
	Boundaries      []BoundarySummary             `json:"boundaries"`
	Edges           []BoundaryEdge                `json:"edges"`
	ExternalImports []ExternalImport              `json:"external_imports,omitempty"`
	Violations      []StructureViolation          `json:"violations"`
	Files           []StructureFile               `json:"files"`
	Unresolved      []analyze.UnresolvedReference `json:"unresolved,omitempty"`
	Truncations     []Truncation                  `json:"truncations,omitempty"`
}

// StructureEntry is one discovered entry point.
type StructureEntry struct {
	Path   string `json:"path"`
	Source string `json:"source"` // manifest:<key>, config, go-main, symbol
}

// BoundarySummary aggregates one architectural boundary.
type BoundarySummary struct {
	Name     string `json:"name"`
	Kind     string `json:"kind"` // app, core, feature, shared, test
	Path     string `json:"path"`
	Files    int    `json:"files"`
	Bytes    int64  `json:"bytes"`
	Exported int    `json:"exported_symbols"`
}

// BoundaryEdge is one resolved cross-boundary dependency direction.
type BoundaryEdge struct {
	From     string   `json:"from"`
	To       string   `json:"to"`
	FromKind string   `json:"from_kind"` // boundary kind of From
	ToKind   string   `json:"to_kind"`   // boundary kind of To
	Kind     string   `json:"kind"`      // imports
	Count    int      `json:"count"`
	Examples []string `json:"examples"`
}

// ExternalImport counts imports that stayed outside the repository.
type ExternalImport struct {
	Specifier string `json:"specifier"`
	Count     int    `json:"count"`
}

// StructureViolation is one rule violation against the boundary model.
type StructureViolation struct {
	Kind   string   `json:"kind"` // feature-imports-feature, boundary-cycle, oversized-file, deep-path
	Detail string   `json:"detail"`
	Paths  []string `json:"paths,omitempty"`
}

// StructureFile is one bounded inventory row.
type StructureFile struct {
	Path     string `json:"path"`
	Boundary string `json:"boundary"`
	Kind     string `json:"kind"`
	Size     int64  `json:"size"`
	Exported int    `json:"exported"`
	Language string `json:"language"`
}

// boundary is the compiled matcher form of a declared or inferred boundary.
type boundary struct {
	Name     string
	Kind     string
	Prefix   string
	Wildcard bool
}

// Structure builds the report from a snapshot and restructure policy.
// A limit <= 0 uses the bounded default.
func Structure(_ context.Context, snap analyze.Snapshot, rules config.StructureRules, limit int) (StructureReport, error) {
	if limit <= 0 {
		limit = structureDefaultLimit
	}
	files := make(map[string]analyze.File, len(snap.Files))
	for _, file := range snap.Files {
		files[file.Path] = file
	}
	exported := exportedCounts(snap.Symbols)
	boundaries := compileBoundaries(rules, files)
	byPath := make([]boundary, len(boundaries))
	copy(byPath, boundaries)
	_ = byPath
	report := StructureReport{
		SchemaVersion: "pan.structure/v1",
		Entries:       structureEntries(snap, rules, files),
		Boundaries:    boundarySummaries(boundaries, files, exported),
	}
	var fileTotal int
	report.Edges, report.ExternalImports = boundaryEdges(snap, boundaries, files, rules)
	report.Violations = structureViolations(snap, report.Edges)
	report.Files, fileTotal = structureFiles(snap, boundaries, exported, limit)
	report.Unresolved = slices.Clone(snap.UnresolvedReferences)
	report.Truncations = append(report.Truncations, snapshotTruncations(snap)...)
	if len(report.Files) < fileTotal {
		report.Truncations = append(report.Truncations, Truncation{
			Field: "files", Shown: len(report.Files), Total: fileTotal, Reason: "bounded file inventory",
		})
	}
	if len(report.Edges) == structureMaxEdges {
		report.Truncations = append(report.Truncations, Truncation{
			Field: "edges", Shown: structureMaxEdges, Total: structureMaxEdges, Reason: "bounded edge list",
		})
	}
	return report, nil
}

// boundarySummaries aggregates files, bytes, and exported symbols per
// boundary over non-test files.
func boundarySummaries(boundaries []boundary, files map[string]analyze.File, exported map[string]int) []BoundarySummary {
	index := map[string]*BoundarySummary{}
	var order []string
	ensure := func(b boundary) *BoundarySummary {
		if s, ok := index[b.Name]; ok {
			return s
		}
		s := &BoundarySummary{Name: b.Name, Kind: b.Kind, Path: b.Prefix}
		if s.Path == "" {
			s.Path = "."
		}
		index[b.Name] = s
		order = append(order, b.Name)
		return s
	}
	for _, b := range boundaries {
		// Feature/test wildcards derive per-subdirectory boundaries at match
		// time, so their declared shells would only add empty rows.
		if b.Wildcard && (b.Kind == "feature" || b.Kind == "test") {
			continue
		}
		ensure(b)
	}
	for p, file := range files {
		if isTestPath(p) {
			continue
		}
		s := ensure(matchBoundary(boundaries, p))
		s.Files++
		s.Bytes += file.Size
		s.Exported += exported[p]
	}
	slices.SortStableFunc(order, func(a, b string) int {
		if index[a].Kind != index[b].Kind {
			return strings.Compare(index[a].Kind, index[b].Kind)
		}
		return strings.Compare(a, b)
	})
	out := make([]BoundarySummary, 0, len(order))
	for _, name := range order {
		out = append(out, *index[name])
	}
	return out
}

// compileBoundaries turns declared rules into matchers, or infers a default
// boundary set: each src/features (or features) subdirectory is a feature,
// conventional core directories are core, and everything else is the app
// boundary.
func compileBoundaries(rules config.StructureRules, files map[string]analyze.File) []boundary {
	var out []boundary
	for _, declared := range rules.Boundaries {
		prefix := strings.TrimSuffix(declared.Path, "/*")
		b := boundary{Kind: declared.Kind, Prefix: prefix, Wildcard: declared.Path != prefix}
		if declared.Name != "" {
			b.Name = declared.Name
		} else {
			b.Name = path.Base(prefix)
		}
		if b.Kind == "" {
			b.Kind = "shared"
		}
		out = append(out, b)
	}
	if len(out) > 0 {
		return sortBoundaries(out)
	}
	seen := map[string]bool{}
	featureRoots := []string{"src/features", "features"}
	for p := range files {
		for _, root := range featureRoots {
			if !strings.HasPrefix(p, root+"/") {
				continue
			}
			rest := strings.TrimPrefix(p, root+"/")
			name, remainder, _ := strings.Cut(rest, "/")
			if name == "" || remainder == "" || seen[root+"/"+name] {
				continue
			}
			seen[root+"/"+name] = true
			out = append(out, boundary{Name: name, Kind: "feature", Prefix: root + "/" + name})
		}
	}
	for _, core := range []string{"src/core", "src/lib", "lib", "core"} {
		if hasUnder(files, core) {
			out = append(out, boundary{Name: path.Base(core), Kind: "core", Prefix: core})
		}
	}
	out = append(out, boundary{Name: "(root)", Kind: "app", Prefix: ""})
	return sortBoundaries(out)
}

// sortBoundaries orders longest-prefix first so specific boundaries win.
func sortBoundaries(in []boundary) []boundary {
	slices.SortStableFunc(in, func(a, b boundary) int {
		return len(b.Prefix) - len(a.Prefix)
	})
	return in
}

func hasUnder(files map[string]analyze.File, dir string) bool {
	for p := range files {
		if strings.HasPrefix(p, dir+"/") {
			return true
		}
	}
	return false
}

// matchBoundary returns the boundary owning p; the empty-prefix app boundary
// is the guaranteed fallback. Feature and test wildcards derive one boundary
// per matched subdirectory, so "src/features/*" yields alpha, beta, ...
// boundaries rather than one merged bucket.
func matchBoundary(boundaries []boundary, p string) boundary {
	for _, b := range boundaries {
		if b.Prefix == "" {
			continue
		}
		if p == b.Prefix || strings.HasPrefix(p, b.Prefix+"/") {
			if b.Wildcard && (b.Kind == "feature" || b.Kind == "test") {
				rest := strings.TrimPrefix(p, b.Prefix+"/")
				name := rest
				if i := strings.Index(rest, "/"); i >= 0 {
					name = rest[:i]
				}
				if name != "" {
					return boundary{Name: name, Kind: b.Kind, Prefix: b.Prefix + "/" + name, Wildcard: true}
				}
			}
			return b
		}
	}
	for _, b := range boundaries {
		if b.Prefix == "" {
			return b
		}
	}
	return boundary{Name: "(root)", Kind: "app"}
}

// exportedCounts maps file path to exported top-level symbol count,
// excluding test files.
func exportedCounts(symbols []analyze.Symbol) map[string]int {
	counts := map[string]int{}
	for _, symbol := range symbols {
		if symbol.Exported && !isTestPath(symbol.Location.Path) {
			counts[symbol.Location.Path]++
		}
	}
	return counts
}

// structureEntries derives entry points from the captured package.json
// (main, module, exports, bin, plus configured manifest keys), explicit
// configuration, Go command mains, and main symbols.
func structureEntries(snap analyze.Snapshot, rules config.StructureRules, files map[string]analyze.File) []StructureEntry {
	var entries []StructureEntry
	seen := map[string]bool{}
	add := func(p, source string) {
		p = path.Clean(strings.TrimPrefix(p, "./"))
		if p == "" || p == "." || seen[p] || !isSourceFile(p) {
			return
		}
		if _, ok := files[p]; !ok {
			return // Entry must point at a captured file.
		}
		seen[p] = true
		entries = append(entries, StructureEntry{Path: p, Source: source})
	}
	for _, explicit := range rules.Entries {
		add(explicit, "config")
	}
	if pkg, ok := snap.Captured["package.json"]; ok {
		var doc map[string]any
		if json.Unmarshal(pkg, &doc) == nil {
			for _, key := range []string{"main", "module"} {
				if s, ok := doc[key].(string); ok {
					add(s, "manifest:"+key)
				}
			}
			for _, key := range []string{"exports", "bin"} {
				collectManifestStrings(doc[key], key, 0, add)
			}
			for _, dotted := range rules.EntryManifests {
				parts := strings.Split(dotted, ".")
				value := doc
				ok := true
				for _, part := range parts[:len(parts)-1] {
					next, isMap := value[part].(map[string]any)
					if !isMap {
						ok = false
						break
					}
					value = next
				}
				if ok {
					collectManifestStrings(value[parts[len(parts)-1]], dotted, 0, add)
				}
			}
		}
	}
	for p := range files {
		if p == "main.go" || strings.HasPrefix(p, "cmd/") && strings.HasSuffix(p, "/main.go") {
			add(p, "go-main")
		}
	}
	for _, symbol := range snap.Symbols {
		if symbol.Name == "main" && symbol.Kind == "function" && !isTestPath(symbol.Location.Path) {
			add(symbol.Location.Path, "symbol")
		}
	}
	slices.SortFunc(entries, func(a, b StructureEntry) int {
		if a.Path != b.Path {
			return strings.Compare(a.Path, b.Path)
		}
		return strings.Compare(a.Source, b.Source)
	})
	return entries
}

// collectManifestStrings walks one manifest value (string, string list, or a
// conditions object) and records every ./-relative file it names.
func collectManifestStrings(value any, key string, depth int, add func(string, string)) {
	if depth > 3 {
		return
	}
	switch typed := value.(type) {
	case string:
		if strings.HasPrefix(typed, "./") {
			add(typed, "manifest:"+key)
		}
	case []any:
		for _, item := range typed {
			collectManifestStrings(item, key, depth+1, add)
		}
	case map[string]any:
		for _, item := range typed {
			collectManifestStrings(item, key, depth+1, add)
		}
	}
}

// boundaryEdges resolves every import edge through the module resolver and
// aggregates cross-boundary directions plus a bounded external summary.
func boundaryEdges(snap analyze.Snapshot, boundaries []boundary, files map[string]analyze.File, rules config.StructureRules) ([]BoundaryEdge, []ExternalImport) {
	resolver := analyze.NewModuleResolver(snap.Captured, rules.Aliases)
	type key struct{ from, to string }
	agg := map[key]*BoundaryEdge{}
	var order []key
	external := map[string]int{}
	for _, edge := range snap.Edges {
		if edge.Kind != "imports" || isTestPath(edge.Location.Path) {
			continue
		}
		target := ""
		for _, candidate := range resolver.Resolve(edge.From, edge.To) {
			if _, ok := files[candidate]; ok {
				target = candidate
				break
			}
		}
		if target == "" {
			if strings.HasPrefix(edge.To, ".") {
				continue // Relative but unresolved; not evidence about boundaries.
			}
			external[externalPrefix(edge.To)]++
			continue
		}
		from := matchBoundary(boundaries, edge.From)
		to := matchBoundary(boundaries, target)
		if from.Name == to.Name {
			continue
		}
		k := key{from.Name, to.Name}
		edgeAgg, ok := agg[k]
		if !ok {
			edgeAgg = &BoundaryEdge{From: from.Name, To: to.Name, FromKind: from.Kind, ToKind: to.Kind, Kind: "imports"}
			agg[k] = edgeAgg
			order = append(order, k)
		}
		edgeAgg.Count++
		if len(edgeAgg.Examples) < structureMaxExamples {
			edgeAgg.Examples = append(edgeAgg.Examples, edge.From+" -> "+target)
		}
	}
	slices.SortFunc(order, func(a, b key) int {
		if a.from != b.from {
			return strings.Compare(a.from, b.from)
		}
		return strings.Compare(a.to, b.to)
	})
	var edges []BoundaryEdge
	for _, k := range order {
		if len(edges) >= structureMaxEdges {
			break
		}
		edges = append(edges, *agg[k])
	}
	externals := make([]ExternalImport, 0, len(external))
	for spec, count := range external {
		externals = append(externals, ExternalImport{Specifier: spec, Count: count})
	}
	slices.SortFunc(externals, func(a, b ExternalImport) int {
		if a.Count != b.Count {
			return b.Count - a.Count
		}
		return strings.Compare(a.Specifier, b.Specifier)
	})
	if len(externals) > structureMaxExternal {
		externals = externals[:structureMaxExternal]
	}
	return edges, externals
}

// externalPrefix collapses one external specifier to its package identity.
func externalPrefix(spec string) string {
	if !strings.HasPrefix(spec, "#") && strings.HasPrefix(spec, "@") {
		parts := strings.SplitN(spec, "/", 3)
		if len(parts) >= 2 {
			return parts[0] + "/" + parts[1]
		}
	}
	name, _, _ := strings.Cut(spec, "/")
	return name
}

// structureViolations reports boundary rule breaks: feature-to-feature
// imports, boundary cycles, oversized files, and deeply nested paths.
func structureViolations(snap analyze.Snapshot, edges []BoundaryEdge) []StructureViolation {
	var violations []StructureViolation
	var overflow bool
	deepCount := 0
	push := func(v StructureViolation) {
		if len(violations) >= structureMaxViolations {
			overflow = true
			return
		}
		violations = append(violations, v)
	}
	for _, edge := range edges {
		if edge.FromKind == "feature" && edge.ToKind == "feature" {
			push(StructureViolation{
				Kind:   "feature-imports-feature",
				Detail: "feature " + edge.From + " imports feature " + edge.To + " (" + strconv.Itoa(edge.Count) + " import edges)",
				Paths:  edge.Examples,
			})
		}
	}
	directed := graph.NewDirected()
	for _, edge := range edges {
		directed.AddEdge(edge.From, edge.To)
	}
	for _, cycle := range directed.Cycles() {
		if len(cycle) > 1 {
			push(StructureViolation{Kind: "boundary-cycle", Detail: strings.Join(cycle, " -> ")})
		}
	}
	var oversized []analyze.File
	for _, file := range snap.Files {
		if isTestPath(file.Path) {
			continue
		}
		if file.Size > structureOversizedByte {
			oversized = append(oversized, file)
		}
		if strings.Count(file.Path, "/") >= structureDeepSegments {
			deepCount++
			if deepCount <= structureMaxDeep {
				push(StructureViolation{Kind: "deep-path", Detail: file.Path})
			}
		}
	}
	slices.SortFunc(oversized, func(a, b analyze.File) int { return int(b.Size - a.Size) })
	for _, file := range oversized {
		push(StructureViolation{Kind: "oversized-file", Detail: file.Path + " (" + strconv.Itoa(int(file.Size)) + " bytes)"})
	}
	if overflow {
		violations = append(violations[:structureMaxViolations-1:structureMaxViolations-1],
			StructureViolation{Kind: "truncated", Detail: "more violations exist beyond the report bound"})
	}
	return violations
}

// structureFiles builds the bounded per-file inventory, returning the rows
// and the total eligible file count.
func structureFiles(snap analyze.Snapshot, boundaries []boundary, exported map[string]int, limit int) ([]StructureFile, int) {
	rows := make([]StructureFile, 0, min(limit, len(snap.Files)))
	total := 0
	for _, file := range snap.Files {
		if isTestPath(file.Path) {
			continue
		}
		total++
		if len(rows) >= limit {
			continue
		}
		b := matchBoundary(boundaries, file.Path)
		rows = append(rows, StructureFile{
			Path:     file.Path,
			Boundary: b.Name,
			Kind:     b.Kind,
			Size:     file.Size,
			Exported: exported[file.Path],
			Language: file.Language,
		})
	}
	return rows, total
}

// snapshotTruncations mirrors snapshot-level truncations into the report.
func snapshotTruncations(snap analyze.Snapshot) []Truncation {
	if snap.UnresolvedTruncation == nil {
		return nil
	}
	t := snap.UnresolvedTruncation
	return []Truncation{{Field: t.Field, Shown: t.Shown, Total: t.Total, Reason: t.Reason}}
}

// isSourceFile admits inventory-worthy source extensions.
func isSourceFile(p string) bool {
	switch path.Ext(p) {
	case ".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs", ".go", ".py":
		return true
	}
	return false
}
