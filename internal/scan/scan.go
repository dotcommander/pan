// Package scan derives deterministic repository evidence packets from an
// analyze.Snapshot plus bounded source reads. Every report is a pure
// function of its inputs: two runs over the same repository state produce
// deeply equal reports. Git-backed packets (Hygiene, Changes) degrade to
// explicit notes when git or history is unavailable, so pan keeps operating
// without any provider, model, or network access.
package scan

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"unicode"

	"github.com/dotcommander/pan/internal/analyze"
)

// Bounds on inspected source keep every packet bounded regardless of
// repository shape. Per-file and per-report caps mirror the truncation
// accounting style of the Pan audit packets pan is grounded in.
const (
	maxLineBytes  = 1 << 20 // longest single source line inspected
	maxScanLines  = 20000   // lines inspected per file
	maxEvidence   = 160     // characters kept in an evidence excerpt
	perFileHitCap = 12      // hits/effects kept per file
	maxReasons    = 12      // risk reasons kept per file
)

// sourceLine is one inspected line of a source file.
type sourceLine struct {
	number int
	text   string
}

// readLines reads bounded lines from captured source. It reports truncated=true when
// the line or line-count bound stopped inspection early, so callers can
// record the truncation instead of silently reporting partial evidence.
func readLines(ctx context.Context, source io.Reader) ([]sourceLine, bool, error) {
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	scanner := bufio.NewScanner(source)
	scanner.Buffer(make([]byte, 0, 64*1024), maxLineBytes)
	var lines []sourceLine
	truncated := false
	for scanner.Scan() {
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
		if len(lines) >= maxScanLines {
			truncated = true
			break
		}
		lines = append(lines, sourceLine{number: len(lines) + 1, text: strings.TrimSpace(scanner.Text())})
	}
	if err := scanner.Err(); err != nil {
		if errors.Is(err, bufio.ErrTooLong) {
			return lines, true, nil
		}
		return nil, false, err
	}
	return lines, truncated, nil
}

func readSourceLines(ctx context.Context, snap analyze.Snapshot, path string) ([]sourceLine, bool, error) {
	data, ok := snap.Source(path)
	if !ok {
		return nil, false, fmt.Errorf("captured source %s unavailable", path)
	}
	return readLines(ctx, bytes.NewReader(data))
}

// evidence normalizes a source line into a bounded excerpt.
func evidence(text string) string {
	joined := strings.Join(strings.Fields(text), " ")
	if len(joined) <= maxEvidence {
		return joined
	}
	return joined[:maxEvidence-3] + "..."
}

// isTestPath reports whether path is test source or test fixture data.
func isTestPath(path string) bool {
	if strings.HasSuffix(path, "_test.go") || strings.Contains(path, "/testdata/") {
		return true
	}
	if strings.Contains(path, "/__tests__/") {
		return true
	}
	base := path
	if i := strings.LastIndexByte(base, '/'); i >= 0 {
		base = base[i+1:]
	}
	dot := strings.LastIndexByte(base, '.')
	if dot <= 0 {
		return false
	}
	stem, ext := base[:dot], base[dot:]
	switch ext {
	case ".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs":
		return strings.HasSuffix(stem, ".test") || strings.HasSuffix(stem, ".spec")
	}
	return false
}

// kebabName converts a CamelCase struct field name into its kebab-case
// command or flag identifier, preserving acronym runs (APIKey → api-key).
func kebabName(value string) string {
	runes := []rune(value)
	var b strings.Builder
	for i, r := range runes {
		if i > 0 && unicode.IsUpper(r) &&
			(unicode.IsLower(runes[i-1]) || unicode.IsDigit(runes[i-1]) ||
				(i+1 < len(runes) && unicode.IsLower(runes[i+1]))) {
			b.WriteByte('-')
		}
		b.WriteRune(unicode.ToLower(r))
	}
	return b.String()
}

func prepareRiskPathTerms(terms []riskPathTerm) []riskPathTerm {
	for i := range terms {
		terms[i].matcher = preparePathTerm(terms[i].Term)
	}
	return terms
}

// pathTermMatcher preserves the historical ASCII word boundaries for bare
// terms; terms containing ./- use substring matching instead.
type pathTermMatcher struct {
	term string
	re   *regexp.Regexp
}

func preparePathTerm(term string) pathTermMatcher {
	matcher := pathTermMatcher{term: term}
	if !strings.ContainsAny(term, "./-") {
		matcher.re = regexp.MustCompile(`(^|[^a-z0-9])` + regexp.QuoteMeta(term) + `([^a-z0-9]|$)`)
	}
	return matcher
}

func (matcher pathTermMatcher) matches(path string) bool {
	if matcher.re == nil {
		return strings.Contains(path, matcher.term)
	}
	return matcher.re.MatchString(path)
}

// pathTermMatches is the one-off matching form; risk tables and custom
// catalogs prepare their matchers once before iterating files.
func pathTermMatches(path, term string) bool {
	return preparePathTerm(term).matches(path)
}
