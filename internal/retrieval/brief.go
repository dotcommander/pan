package retrieval

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/dotcommander/pan/internal/analyze"
	"github.com/dotcommander/pan/internal/codemap"
	"github.com/dotcommander/pan/internal/config"
	"github.com/dotcommander/pan/internal/ranking"
	"github.com/dotcommander/pan/internal/scan"
	"github.com/dotcommander/pan/internal/sys"
)

type Verification struct {
	Build string `json:"build"`
	Test  string `json:"test"`
	Vet   string `json:"vet,omitempty"`
}

const UnknownVerification = "(unknown)"

// VerifyCommands detects conventional build/test/vet commands at root.
func VerifyCommands(root string) Verification {
	exists := func(name string) bool {
		info, err := os.Stat(filepath.Join(root, name))
		return err == nil && !info.IsDir()
	}
	switch {
	case exists("go.mod"):
		return Verification{"go build ./...", "go test ./...", "go vet ./..."}
	case exists("package.json"):
		return Verification{Build: "npm run build", Test: "npm test"}
	default:
		return Verification{Build: UnknownVerification, Test: UnknownVerification}
	}
}

type GitState struct {
	Branch string   `json:"branch"`
	Dirty  []string `json:"dirty,omitempty"`
	Recent []string `json:"recent,omitempty"`
}

// BriefGitState preserves leading porcelain status columns for brief presenters.
func BriefGitState(ctx context.Context, root string, limits sys.Limits) GitState {
	raw := func(args ...string) string {
		callCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		output, err := sys.RunGit(callCtx, sys.GitCommand(root, args...), limits)
		if err != nil {
			return ""
		}
		return strings.TrimRight(string(output.Stdout), "\r\n")
	}
	lines := func(output string) []string {
		if output == "" {
			return nil
		}
		return strings.Split(output, "\n")
	}
	branch := strings.TrimSpace(raw("branch", "--show-current"))
	if branch == "" {
		branch = "(none)"
	}
	return GitState{Branch: branch, Dirty: lines(raw("status", "--short")), Recent: lines(raw("log", "-3", "--format=%s"))}
}

// BriefEntry is one ranked file in the brief orientation list.
type BriefEntry struct {
	Path        string         `json:"path"`
	Score       int            `json:"score"`
	Tag         string         `json:"tag,omitempty"`
	Class       string         `json:"class,omitempty"`
	Components  map[string]int `json:"components,omitempty"`
	Why         []string       `json:"why,omitempty"`
	CallerCount int            `json:"caller_count,omitempty"`
	Tested      bool           `json:"tested,omitempty"`
	IntentHits  int            `json:"intent_hits,omitempty"`
	Confidence  string         `json:"confidence,omitempty"`
	Families    map[string]int `json:"families,omitempty"`
}

// BriefResult carries orientation data for a task-oriented repository brief.
type BriefResult struct {
	Snapshot     analyze.Snapshot
	Entries      []BriefEntry
	Map          codemap.Result
	Coverage     BriefCoverage
	NextCommands []BriefNextCommand `json:"next_commands,omitempty"`
	Budget       BriefBudget
}

// BriefNextCommand suggests one follow-up CLI invocation for a brief.
type BriefNextCommand struct {
	Args   []string `json:"args"`
	Reason string   `json:"reason"`
}

// BriefCoverage records analysis completeness and configured bounds.
type BriefCoverage struct {
	AnalyzedFiles int            `json:"analyzed_files"`
	TotalFiles    *int           `json:"total_files"`
	Complete      bool           `json:"complete"`
	Limits        []string       `json:"limits,omitempty"`
	Skipped       []string       `json:"skipped,omitempty"`
	SkippedCount  int            `json:"skipped_count"`
	Classes       map[string]int `json:"classes,omitempty"`
	Bounds        BriefBounds    `json:"bounds"`
}

// BriefBounds records the analysis limits used to produce a brief.
type BriefBounds struct {
	MaxFiles      int   `json:"max_files"`
	MaxFileBytes  int64 `json:"max_file_bytes"`
	MaxTotalBytes int64 `json:"max_total_bytes"`
	MaxNodes      int   `json:"max_nodes"`
}

// BriefBudget records the requested and used rendered-brief budget.
type BriefBudget struct {
	Unit        string               `json:"unit"`
	Requested   int                  `json:"requested"`
	Used        int                  `json:"used"`
	Scope       string               `json:"scope"`
	Truncations []analyze.Truncation `json:"truncations,omitempty"`
}

// BuildBrief constructs the task-oriented summary from one snapshot.
func BuildBrief(snap analyze.Snapshot, cfg config.Config, intent string, budget int) BriefResult {
	ranked := ranking.Rank(snap, sys.ModulePathBytes(snap.Captured["go.mod"]), ranking.Options{Intent: intent})
	production := OrderForGoal(snap, productionRanked(ranked), intent)
	selected := production[:min(20, len(production))]
	entries := make([]BriefEntry, 0, len(selected))
	classes := make(map[string]int)
	for _, rf := range ranked {
		classes[string(rf.Class)]++
	}
	for _, rf := range selected {
		entries = append(entries, BriefEntry{
			Path: rf.Path, Score: rf.Score, Tag: rf.Tag,
			Class: string(rf.Class), Components: rf.Components, Why: briefWhy(rf.Components),
			CallerCount: rf.CallerCount, Tested: rf.Tested, IntentHits: rf.IntentHits,
			Confidence: rf.Confidence, Families: codemap.SymbolFamilies(rf.Symbols),
		})
	}
	cfg = cfg.Normalized()
	var totalFiles *int
	if snap.Status.Complete {
		total := len(snap.Files)
		totalFiles = &total
	}
	coverage := BriefCoverage{
		AnalyzedFiles: len(snap.Files), TotalFiles: totalFiles,
		Complete: snap.Status.Complete, Limits: snap.Status.Limits, Skipped: snap.Status.Skipped,
		SkippedCount: snap.Status.SkippedCount, Classes: classes,
		Bounds: BriefBounds{MaxFiles: cfg.MaxFiles, MaxFileBytes: cfg.MaxFileBytes, MaxTotalBytes: cfg.MaxTotalBytes, MaxNodes: cfg.MaxNodes},
	}
	encoded, _ := json.Marshal(struct {
		Instructions []string     `json:"instructions"`
		Entries      []BriefEntry `json:"top_files"`
	}{snap.Instructions, entries})
	return BriefResult{
		Snapshot:     snap,
		Entries:      entries,
		Map:          codemap.Build(selected, codemap.Options{Mode: codemap.ModeEnriched, Tokens: budget, Root: snap.Root, Captured: snap.Captured, Edges: snap.Edges}),
		Coverage:     coverage,
		NextCommands: briefCallCommands(snap, selected),
		Budget:       BriefBudget{Unit: "bytes", Requested: budget, Used: len(encoded), Scope: "instructions and top_files"},
	}
}

func productionRanked(ranked []ranking.RankedFile) []ranking.RankedFile {
	production := make([]ranking.RankedFile, 0, len(ranked))
	for _, file := range ranked {
		if file.Class == sys.ClassProduction {
			production = append(production, file)
		}
	}
	return production
}

func briefWhy(components map[string]int) []string {
	type component struct {
		name  string
		score int
	}
	items := make([]component, 0, len(components))
	for name, score := range components {
		if score != 0 {
			items = append(items, component{name, score})
		}
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].score != items[j].score {
			return items[i].score > items[j].score
		}
		return items[i].name < items[j].name
	})
	if len(items) > 3 {
		items = items[:3]
	}
	labels := map[string]string{
		ranking.ComponentEntry:       "application entry point",
		ranking.ComponentOrientation: "repository orientation file",
		ranking.ComponentSymbols:     "defines structural symbols",
		ranking.ComponentDepth:       "near the repository root",
		ranking.ComponentImports:     "widely imported owner",
		ranking.ComponentCallers:     "called from multiple locations",
		ranking.ComponentTests:       "has nearby test evidence",
		ranking.ComponentTestDemote:  "test-only file",
		ranking.ComponentIntent:      "matches the requested intent",
		ranking.ComponentConsumed:    "already selected by the agent",
	}
	out := make([]string, len(items))
	for i, item := range items {
		out[i] = labels[item.name]
		if out[i] == "" {
			out[i] = fmt.Sprintf("ranking signal %s", item.name)
		}
	}
	return out
}

type briefCallTarget struct {
	path string
	name string
	line int
}

func briefCallCommands(snap analyze.Snapshot, ranked []ranking.RankedFile) []BriefNextCommand {
	declarations := make(map[briefCallTarget]struct{})
	names := make(map[string]int)
	lexicalTargets := make(map[string]briefCallTarget)
	for _, symbol := range snap.Symbols {
		names[symbol.Name]++
		if symbol.Kind != "function" && symbol.Kind != "method" {
			continue
		}
		target := briefCallTarget{symbol.Location.Path, symbol.Name, symbol.Location.Line}
		declarations[target] = struct{}{}
		lexicalTargets[symbol.Name] = target
	}
	callers := make(map[briefCallTarget]map[string]struct{})
	for _, edge := range snap.Edges {
		if edge.Kind != "calls" {
			continue
		}
		var target briefCallTarget
		if edge.Target != nil {
			target = briefCallTarget{edge.Target.Path, edge.To, edge.Target.Line}
		} else if edge.Confidence == analyze.ConfidenceLexical && names[edge.To] == 1 {
			target = lexicalTargets[edge.To]
		} else {
			continue
		}
		if _, ok := declarations[target]; !ok || edge.Location.Path == "" || edge.Location.Path == target.path {
			continue
		}
		if callers[target] == nil {
			callers[target] = make(map[string]struct{})
		}
		callers[target][edge.Location.Path] = struct{}{}
	}
	for _, file := range ranked {
		for _, symbol := range file.Symbols {
			if symbol.Kind != "function" && symbol.Kind != "method" {
				continue
			}
			target := briefCallTarget{file.Path, symbol.Name, symbol.Location.Line}
			if len(callers[target]) < 2 {
				continue
			}
			handle := SymbolHandle(file.Path, symbol)
			if handle == "" {
				continue
			}
			return []BriefNextCommand{{
				Args:   []string{"flow", "calls", handle, "--depth", "2"},
				Reason: "trace callers of a highly connected symbol",
			}}
		}
	}
	return nil
}

// MapInputs prepares ranked files and codemap options from one snapshot.
func MapInputs(ctx context.Context, snap analyze.Snapshot, opts codemap.Options) ([]ranking.RankedFile, codemap.Options, error) {
	ranked := ranking.Rank(snap, sys.ModulePathBytes(snap.Captured["go.mod"]), ranking.Options{Intent: opts.Intent, Consumed: opts.Consumed, IncludeTests: opts.IncludeTests})
	opts.Root, opts.Edges, opts.Captured = snap.Root, snap.Edges, snap.Captured
	if opts.SymbolRefs {
		if err := ranking.ApplySymbolReferenceBonusContext(ctx, snap, ranked); err != nil {
			return nil, opts, err
		}
	}
	if opts.Calls {
		ranking.ApplyCallEdgeBonus(ranked, snap.Edges, opts.CallsThreshold, opts.CallsIncludeTests)
	}
	return ranked, opts, nil
}

// BuildContextImpact constructs the evidence-backed impact packet for one file.
func BuildContextImpact(ctx context.Context, snap analyze.Snapshot, file string) (ImpactResult, error) {
	if strings.TrimSpace(file) == "" {
		return ImpactResult{}, errors.New("file is required")
	}
	rel, err := sys.RelativePath(snap.Root, file)
	if err != nil || rel == "." {
		return ImpactResult{}, fmt.Errorf("file %q is outside repository root", file)
	}
	ranked := ranking.Rank(snap, sys.ModulePathBytes(snap.Captured["go.mod"]), ranking.Options{})
	result, ok := Impact(ranked, rel)
	if !ok {
		return ImpactResult{}, fmt.Errorf("file %q not found in analyzed snapshot", rel)
	}
	effects, err := scan.Effects(ctx, snap, 0)
	if err != nil {
		return ImpactResult{}, err
	}
	result.Boundaries = scan.EffectBoundaries(effects, rel)
	return result, nil
}
