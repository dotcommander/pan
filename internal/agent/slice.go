package agent

import (
	"context"
	"encoding/json"
	"errors"
	"go/ast"
	"path"
	"slices"
	"strings"

	"github.com/dotcommander/pan/internal/analyze"
	"github.com/dotcommander/pan/internal/review"
	"github.com/dotcommander/pan/internal/scan"
	"github.com/dotcommander/pan/internal/sys"
)

var componentKindOrder = []string{"target", "importer", "imported", "test", "support"}

const (
	maxImporterComponents = 3
	maxImportedComponents = 3
	maxTestComponents     = 2
	maxSupportComponents  = 2
	lexicalContextRadius  = 8
)

type contextComponentPlan struct {
	targetIdx int
	targetID  string
	kind      string
	path      string
	atomic    bool
	component ContextComponent
}

func contextTargetID(row review.ReadItem) string {
	if row.EvidenceID != "" {
		return row.EvidenceID
	}
	return row.Path
}

func contextBudgetOmission(plan contextComponentPlan) string {
	return "target:" + plan.targetID + ":component:" + plan.kind + ":" + plan.path + ":budget"
}

func planContextComponents(ctx context.Context, snap analyze.Snapshot, rows []review.ReadItem, sources map[string]agentSource, redacted map[string]bool) ([]contextComponentPlan, []string) {
	modulePath := sys.ModulePathBytes(snap.Captured["go.mod"])
	filesByPath := make(map[string]analyze.File, len(snap.Files))
	pkgGoFiles := make(map[string][]string)
	for _, file := range snap.Files {
		clean := path.Clean(file.Path)
		filesByPath[clean] = file
		if file.Language == analyze.LanguageGo && sys.ClassifyFile(clean, file.Language, file.Generated) == sys.ClassProduction {
			dir := path.Dir(clean)
			pkgGoFiles[dir] = append(pkgGoFiles[dir], clean)
		}
	}
	for dir := range pkgGoFiles {
		slices.Sort(pkgGoFiles[dir])
	}

	resolutions := make([]string, len(rows))
	var plans []contextComponentPlan
	for i, row := range rows {
		targetPath := path.Clean(row.Path)
		targetID := contextTargetID(row)
		if redacted[row.Path] {
			resolutions[i] = "redacted"
			plans = append(plans, contextComponentPlan{
				targetIdx: i,
				targetID:  targetID,
				kind:      "target",
				path:      row.Path,
				atomic:    true,
				component: ContextComponent{Kind: "target", Path: row.Path, Text: RedactedSecretMarker},
			})
			continue
		}
		src, ok := sources[row.Path]
		if !ok {
			resolutions[i] = "not_captured"
			continue
		}
		sliced, res := sliceTargetSource(ctx, snap, targetPath, src.Content)
		resolutions[i] = res
		plans = append(plans, contextComponentPlan{
			targetIdx: i,
			targetID:  targetID,
			kind:      "target",
			path:      row.Path,
			component: ContextComponent{Kind: "target", Path: row.Path, Text: sys.ScrubSecrets(sliced)},
		})

		importers, imported := neighborImportPaths(snap, targetPath, modulePath, filesByPath, pkgGoFiles)
		for _, p := range importers {
			plans = appendNeighborPlan(plans, i, targetID, "importer", p, sources, redacted)
		}
		for _, p := range imported {
			plans = appendNeighborPlan(plans, i, targetID, "imported", p, sources, redacted)
		}
		for _, p := range siblingTestPaths(snap.Files, targetPath) {
			plans = appendNeighborPlan(plans, i, targetID, "test", p, sources, redacted)
		}
		for _, p := range contextSupportPaths(snap.Files, targetPath) {
			plans = appendNeighborPlan(plans, i, targetID, "support", p, sources, redacted)
		}
	}

	ordered := make([]contextComponentPlan, 0, len(plans))
	for _, kind := range componentKindOrder {
		for _, plan := range plans {
			if plan.kind == kind {
				ordered = append(ordered, plan)
			}
		}
	}
	return ordered, resolutions
}

func appendNeighborPlan(plans []contextComponentPlan, targetIdx int, targetID, kind, relPath string, sources map[string]agentSource, redacted map[string]bool) []contextComponentPlan {
	if redacted[relPath] {
		return append(plans, contextComponentPlan{
			targetIdx: targetIdx,
			targetID:  targetID,
			kind:      kind,
			path:      relPath,
			atomic:    true,
			component: ContextComponent{Kind: kind, Path: relPath, Text: RedactedSecretMarker},
		})
	}
	src, ok := sources[relPath]
	if !ok {
		return plans
	}
	return append(plans, contextComponentPlan{
		targetIdx: targetIdx,
		targetID:  targetID,
		kind:      kind,
		path:      relPath,
		component: ContextComponent{Kind: kind, Path: relPath, Text: sys.ScrubSecrets(src.Content)},
	})
}

func sliceTargetSource(ctx context.Context, snap analyze.Snapshot, rel, content string) (string, string) {
	evidenceLine := scan.FirstRiskEvidenceLine(ctx, snap, rel)
	if strings.HasSuffix(strings.ToLower(rel), ".go") && evidenceLine > 0 && snap.GoSyntax != nil {
		if decl, ok := goDeclarationSpan(snap, rel, content, evidenceLine); ok {
			return decl, "go_declaration"
		}
	}
	line := evidenceLine
	if line <= 0 {
		line = 1
	}
	return sliceSourceLines(content, line-lexicalContextRadius, line+lexicalContextRadius), "lexical"
}

func goDeclarationSpan(snap analyze.Snapshot, rel, content string, line int) (string, bool) {
	file := snap.GoSyntax.Files[rel]
	if file == nil || len(file.Decls) == 0 || snap.GoSyntax.FileSet == nil {
		return "", false
	}
	fset := snap.GoSyntax.FileSet
	for _, decl := range file.Decls {
		startPos := decl.Pos()
		switch d := decl.(type) {
		case *ast.FuncDecl:
			if d.Doc != nil {
				startPos = d.Doc.Pos()
			}
		case *ast.GenDecl:
			if d.Doc != nil {
				startPos = d.Doc.Pos()
			}
		default:
			continue
		}
		start := fset.PositionFor(startPos, false).Line
		end := fset.PositionFor(decl.End(), false).Line
		if start <= line && line <= end {
			return sliceSourceLines(content, start, end), true
		}
	}
	return "", false
}

func sliceSourceLines(content string, start, end int) string {
	lines := strings.Split(content, "\n")
	if len(lines) == 0 {
		return ""
	}
	if start < 1 {
		start = 1
	}
	if end > len(lines) {
		end = len(lines)
	}
	if start > end {
		return ""
	}
	return strings.Join(lines[start-1:end], "\n")
}

func neighborImportPaths(snap analyze.Snapshot, target, modulePath string, filesByPath map[string]analyze.File, pkgGoFiles map[string][]string) (importers, imported []string) {
	targetDir := path.Dir(target)
	targetImportPath := ""
	if modulePath != "" && strings.HasSuffix(strings.ToLower(target), ".go") {
		if targetDir == "." {
			targetImportPath = modulePath
		} else {
			targetImportPath = modulePath + "/" + targetDir
		}
	}
	seenImporters := map[string]bool{}
	seenImported := map[string]bool{}
	for _, edge := range snap.Edges {
		if edge.Kind != "imports" {
			continue
		}
		if edge.To == target || (targetImportPath != "" && edge.To == targetImportPath && path.Dir(edge.From) != targetDir) {
			if _, ok := filesByPath[edge.From]; ok && edge.From != target && !seenImporters[edge.From] {
				seenImporters[edge.From] = true
				importers = append(importers, edge.From)
			}
		}
		if edge.From == target {
			if _, ok := filesByPath[edge.To]; ok && edge.To != target && !seenImported[edge.To] {
				seenImported[edge.To] = true
				imported = append(imported, edge.To)
				continue
			}
			if modulePath != "" && (edge.To == modulePath || strings.HasPrefix(edge.To, modulePath+"/")) {
				dir := "."
				if edge.To != modulePath {
					dir = strings.TrimPrefix(edge.To, modulePath+"/")
				}
				if dir == targetDir {
					continue
				}
				owners := pkgGoFiles[dir]
				for _, owner := range owners[:min(2, len(owners))] {
					if owner != target && !seenImported[owner] {
						seenImported[owner] = true
						imported = append(imported, owner)
					}
				}
			}
		}
	}
	slices.SortFunc(importers, func(a, b string) int {
		ta := isTestNeighbor(a)
		tb := isTestNeighbor(b)
		if ta != tb {
			if ta {
				return 1
			}
			return -1
		}
		return strings.Compare(a, b)
	})
	slices.Sort(imported)
	if len(importers) > maxImporterComponents {
		importers = importers[:maxImporterComponents]
	}
	if len(imported) > maxImportedComponents {
		imported = imported[:maxImportedComponents]
	}
	return importers, imported
}

func isTestNeighbor(rel string) bool {
	f := sys.ClassifyFile(rel, analyze.LanguageForPath(rel), false)
	return f == sys.ClassTest
}

func siblingTestPaths(files []analyze.File, target string) []string {
	dir := path.Dir(target)
	stem := strings.TrimSuffix(path.Base(target), path.Ext(target))
	var out []string
	for _, file := range files {
		clean := path.Clean(file.Path)
		if clean == target || path.Dir(clean) != dir {
			continue
		}
		if sys.ClassifyFile(clean, file.Language, file.Generated) == sys.ClassTest {
			out = append(out, clean)
		}
	}
	slices.SortFunc(out, func(a, b string) int {
		ma := strings.HasPrefix(path.Base(a), stem+"_test.") || strings.HasPrefix(path.Base(a), stem+".test.") || strings.HasPrefix(path.Base(a), stem+".spec.")
		mb := strings.HasPrefix(path.Base(b), stem+"_test.") || strings.HasPrefix(path.Base(b), stem+".test.") || strings.HasPrefix(path.Base(b), stem+".spec.")
		if ma != mb {
			if ma {
				return -1
			}
			return 1
		}
		return strings.Compare(a, b)
	})
	if len(out) > maxTestComponents {
		out = out[:maxTestComponents]
	}
	return out
}

func contextSupportPaths(files []analyze.File, target string) []string {
	targetDir := path.Dir(target)
	var out []string
	for _, file := range files {
		clean := path.Clean(file.Path)
		if clean == target {
			continue
		}
		dir := path.Dir(clean)
		if dir != targetDir && dir != "." {
			continue
		}
		base := strings.ToLower(path.Base(clean))
		isDoc := base == "readme.md" || base == "agents.md" || strings.HasSuffix(base, ".md")
		isManifest := base == "go.mod" || base == "package.json" || base == "composer.json" || base == "cargo.toml" || base == "pyproject.toml" || base == "requirements.txt"
		if isDoc || isManifest {
			out = append(out, clean)
		}
	}
	slices.Sort(out)
	if len(out) > maxSupportComponents {
		out = out[:maxSupportComponents]
	}
	return out
}

func fitContextComponent(packet ContextPacket, plan contextComponentPlan, reserveOmissions []string) ContextPacket {
	full := cloneContextPacket(packet)
	full.Targets[plan.targetIdx].Components = append(full.Targets[plan.targetIdx].Components, plan.component)
	if fitted, ok := contextPacketFitsWithReserve(full, reserveOmissions); ok {
		return fitted
	}
	omission := contextBudgetOmission(plan)
	if !plan.atomic {
		prefix := largestUTF8ComponentPrefix(packet, plan, omission, reserveOmissions)
		if prefix != "" {
			next := cloneContextPacket(packet)
			trimmed := plan.component
			trimmed.Text = prefix
			next.Targets[plan.targetIdx].Components = append(next.Targets[plan.targetIdx].Components, trimmed)
			next.Omissions = appendUniqueOmission(next.Omissions, omission)
			if fitted, ok := contextPacketFitsWithReserve(next, reserveOmissions); ok {
				return fitted
			}
		}
	}
	withOmission := cloneContextPacket(packet)
	withOmission.Omissions = appendUniqueOmission(withOmission.Omissions, omission)
	if fitted, ok := contextPacketFits(withOmission); ok {
		return fitted
	}
	return packet
}

func largestUTF8ComponentPrefix(packet ContextPacket, plan contextComponentPlan, omission string, reserveOmissions []string) string {
	text := plan.component.Text
	if text == "" {
		return ""
	}
	boundaries := make([]int, 1, len(text)+1)
	for offset := range text {
		if offset > 0 {
			boundaries = append(boundaries, offset)
		}
	}
	boundaries = append(boundaries, len(text))
	low, high := 0, len(boundaries)-1
	for low < high {
		mid := low + (high-low+1)/2
		candidate := cloneContextPacket(packet)
		trimmed := plan.component
		trimmed.Text = text[:boundaries[mid]]
		candidate.Targets[plan.targetIdx].Components = append(candidate.Targets[plan.targetIdx].Components, trimmed)
		candidate.Omissions = appendUniqueOmission(candidate.Omissions, omission)
		if _, ok := contextPacketFitsWithReserve(candidate, reserveOmissions); ok {
			low = mid
		} else {
			high = mid - 1
		}
	}
	return text[:boundaries[low]]
}

func contextPacketFitsWithReserve(packet ContextPacket, reserveOmissions []string) (ContextPacket, bool) {
	if len(reserveOmissions) == 0 {
		return contextPacketFits(packet)
	}
	probe := cloneContextPacket(packet)
	for _, item := range reserveOmissions {
		probe.Omissions = appendUniqueOmission(probe.Omissions, item)
	}
	if _, ok := contextPacketFits(probe); !ok {
		return ContextPacket{}, false
	}
	return contextPacketFits(packet)
}

func contextPacketFits(packet ContextPacket) (ContextPacket, bool) {
	converged, err := convergeContextPacketSize(packet)
	return converged, err == nil && converged.UsedBytes <= converged.BudgetBytes
}

func convergeContextPacketSize(packet ContextPacket) (ContextPacket, error) {
	if len(packet.Omissions) > 1 {
		slices.Sort(packet.Omissions)
	}
	for range 12 {
		encoded, err := json.Marshal(packet)
		if err != nil {
			return ContextPacket{}, err
		}
		if packet.UsedBytes == len(encoded) {
			return packet, nil
		}
		packet.UsedBytes = len(encoded)
	}
	return ContextPacket{}, errors.New("context packet size did not converge")
}

func cloneContextPacket(packet ContextPacket) ContextPacket {
	out := packet
	out.Targets = make([]ContextTarget, len(packet.Targets))
	for i := range packet.Targets {
		out.Targets[i] = packet.Targets[i]
		out.Targets[i].Components = slices.Clone(packet.Targets[i].Components)
		out.Targets[i].Why = slices.Clone(packet.Targets[i].Why)
	}
	out.Omissions = slices.Clone(packet.Omissions)
	return out
}

func appendUniqueOmission(omissions []string, item string) []string {
	if slices.Contains(omissions, item) {
		return omissions
	}
	return append(omissions, item)
}
