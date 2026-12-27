package scan

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/dotcommander/pan/internal/analyze"
	"github.com/dotcommander/pan/internal/fileclass"
)

const (
	maxRepoStaleMarkerCandidates = 200
	staleMarkerBlameBatchSize    = 32
	staleMarkerMinAgeDays        = 180
	maxMarkerScanFileBytes       = 1 << 20
)

var commentMarkerRe = regexp.MustCompile(`\b(?:TODO|FIXME|HACK|XXX)\b`)

type staleMarkerStats struct {
	staleCount int
	oldestDays int
}

type markerCandidate struct {
	path string
	line int
}

func staleMarkersFromSnapshot(ctx context.Context, root string, snap analyze.Snapshot, asOf time.Time) map[string]staleMarkerStats {
	files := slices.Clone(snap.Files)
	slices.SortFunc(files, func(a, b analyze.File) int {
		return strings.Compare(a.Path, b.Path)
	})
	var candidates []markerCandidate
	for _, file := range files {
		if len(candidates) >= maxRepoStaleMarkerCandidates {
			break
		}
		if fileclass.Classify(file.Path, file.Language, file.Generated) != fileclass.Production {
			continue
		}
		if !isMarkerSourceExt(file.Path) {
			continue
		}
		data, ok := snap.Source(file.Path)
		if !ok {
			continue
		}
		candidates = appendCommentMarkers(candidates, file.Path, string(data))
	}
	return blameStaleMarkers(ctx, root, candidates, referenceNow(asOf))
}

func staleMarkersFromGitFiles(ctx context.Context, root string, asOf time.Time) map[string]staleMarkerStats {
	out, err := readGitBounded(
		ctx, root, maxGitOutputBytes,
		"-c", "core.quotepath=off",
		"ls-files", "--", ".",
	)
	if err != nil || out == "" {
		return nil
	}
	scope, err := os.OpenRoot(root)
	if err != nil {
		return nil
	}
	defer func() { _ = scope.Close() }()

	paths := strings.Split(out, "\n")
	slices.Sort(paths)
	var candidates []markerCandidate
	for _, raw := range paths {
		if len(candidates) >= maxRepoStaleMarkerCandidates {
			break
		}
		rel := strings.TrimSpace(strings.TrimRight(raw, "\r"))
		if rel == "" || !isMarkerSourceExt(rel) {
			continue
		}
		lang := analyze.LanguageForPath(rel)
		if fileclass.Classify(rel, lang, false) != fileclass.Production {
			continue
		}
		data, ok := readBoundedMarkerFile(scope, rel)
		if !ok {
			continue
		}
		candidates = appendCommentMarkers(candidates, rel, string(data))
	}
	return blameStaleMarkers(ctx, root, candidates, referenceNow(asOf))
}

func readBoundedMarkerFile(scope *os.Root, rel string) ([]byte, bool) {
	file, err := scope.Open(filepath.FromSlash(rel))
	if err != nil {
		return nil, false
	}
	defer func() { _ = file.Close() }()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxMarkerScanFileBytes {
		return nil, false
	}
	data, err := io.ReadAll(io.LimitReader(file, maxMarkerScanFileBytes+1))
	if err != nil || int64(len(data)) > maxMarkerScanFileBytes {
		return nil, false
	}
	return data, true
}

func isMarkerSourceExt(rel string) bool {
	switch strings.ToLower(filepath.Ext(rel)) {
	case ".go", ".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs", ".py", ".php", ".rb", ".java", ".rs", ".c", ".cc", ".cpp", ".h", ".hpp":
		return true
	default:
		return false
	}
}

func appendCommentMarkers(dst []markerCandidate, rel, text string) []markerCandidate {
	for i, raw := range strings.Split(text, "\n") {
		if len(dst) >= maxRepoStaleMarkerCandidates {
			return dst
		}
		trimmed := strings.TrimSpace(raw)
		if !strings.HasPrefix(trimmed, "//") &&
			!strings.HasPrefix(trimmed, "#") &&
			!strings.HasPrefix(trimmed, "/*") &&
			!strings.HasPrefix(trimmed, "*") {
			continue
		}
		if commentMarkerRe.MatchString(trimmed) {
			dst = append(dst, markerCandidate{path: rel, line: i + 1})
		}
	}
	return dst
}

func blameStaleMarkers(ctx context.Context, root string, candidates []markerCandidate, refNow time.Time) map[string]staleMarkerStats {
	if len(candidates) == 0 {
		return nil
	}
	byFile := make(map[string][]int)
	var order []string
	for _, c := range candidates {
		if _, exists := byFile[c.path]; !exists {
			order = append(order, c.path)
		}
		byFile[c.path] = append(byFile[c.path], c.line)
	}
	stale := make(map[string]staleMarkerStats)
	for _, rel := range order {
		if ctx.Err() != nil {
			return stale
		}
		lines := byFile[rel]
		for start := 0; start < len(lines); start += staleMarkerBlameBatchSize {
			batch := lines[start:min(start+staleMarkerBlameBatchSize, len(lines))]
			times := blameLineBatch(ctx, root, rel, batch)
			for _, line := range batch {
				seconds, ok := times[line]
				if !ok {
					continue
				}
				ageDays := int(refNow.Sub(time.Unix(seconds, 0)).Hours() / 24)
				if ageDays < staleMarkerMinAgeDays {
					continue
				}
				stats := stale[rel]
				stats.staleCount++
				if ageDays > stats.oldestDays {
					stats.oldestDays = ageDays
				}
				stale[rel] = stats
			}
		}
	}
	return stale
}

func blameLineBatch(ctx context.Context, root, rel string, lines []int) map[int]int64 {
	args := make([]string, 0, 2+len(lines)*2+2)
	args = append(args, "blame", "--line-porcelain")
	for _, line := range lines {
		spec := strconv.Itoa(line)
		args = append(args, "-L", spec+","+spec)
	}
	args = append(args, "--", rel)
	out, err := readGitBounded(ctx, root, maxGitOutputBytes, args...)
	if err == nil {
		return parseBlameAuthorTimes(out)
	}
	if ctx.Err() != nil || len(lines) == 1 {
		return nil
	}
	// Isolate single-line failures (e.g., uncommitted or shifted lines) so
	// other markers in the batch keep their age evidence.
	times := make(map[int]int64, len(lines))
	for _, line := range lines {
		if ctx.Err() != nil {
			break
		}
		spec := strconv.Itoa(line)
		one, oneErr := readGitBounded(ctx, root, maxGitOutputBytes, "blame", "--line-porcelain", "-L", spec+","+spec, "--", rel)
		if oneErr != nil {
			continue
		}
		if sec, ok := parseBlameAuthorTimes(one)[line]; ok {
			times[line] = sec
		}
	}
	return times
}

func parseBlameAuthorTimes(out string) map[int]int64 {
	times := make(map[int]int64)
	lineNumber := 0
	for _, raw := range strings.Split(out, "\n") {
		line := strings.TrimRight(raw, "\r")
		if strings.HasPrefix(line, "\t") {
			lineNumber = 0
			continue
		}
		fields := strings.Fields(line)
		if (len(fields) == 3 || len(fields) == 4) && hashPattern.MatchString(fields[0]) {
			if n, err := strconv.Atoi(fields[2]); err == nil && n > 0 {
				lineNumber = n
			}
			continue
		}
		if lineNumber > 0 && len(fields) == 2 && fields[0] == "author-time" {
			if seconds, err := strconv.ParseInt(fields[1], 10, 64); err == nil {
				times[lineNumber] = seconds
			}
		}
	}
	return times
}
