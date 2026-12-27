package scan

import (
	"strings"
)

// documentationOnlySource reports whether a source file is essentially prose:
// at least 10 non-blank lines with at most 3 non-comment code lines (such as
// package doc.go files). Prose naturally contains code-risk vocabulary, so
// callers skip content-risk detectors and record doc_only:content_patterns_skipped.
func documentationOnlySource(lines []sourceLine) bool {
	codeLines := 0
	nonBlank := 0
	inBlockComment := false
	for _, entry := range lines {
		line := strings.TrimSpace(entry.text)
		if line == "" {
			continue
		}
		nonBlank++
		if inBlockComment {
			if strings.Contains(line, "*/") {
				inBlockComment = false
			}
			continue
		}
		if strings.HasPrefix(line, "//") || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "/*") {
			if !strings.Contains(line, "*/") {
				inBlockComment = true
			}
			continue
		}
		codeLines++
		if codeLines > 3 {
			return false
		}
	}
	return nonBlank >= 10
}

// stripDetectorLiterals blanks out lines declaring compiled regexes or
// scanner pattern-table entries while preserving original line numbers so
// pan's risk scanner never self-flags its own detector definitions.
func stripDetectorLiterals(lines []sourceLine) []sourceLine {
	out := make([]sourceLine, len(lines))
	for i, entry := range lines {
		if isDetectorLiteralLine(entry.text) {
			out[i] = sourceLine{number: entry.number, text: ""}
			continue
		}
		out[i] = entry
	}
	return out
}

func isDetectorLiteralLine(text string) bool {
	lower := strings.ToLower(text)
	switch {
	case strings.Contains(lower, "regexp.mustcompile"),
		strings.Contains(lower, "regexp2.compile"),
		strings.Contains(lower, "regexpmust("),
		strings.Contains(lower, "fallbackcontentterms"),
		strings.Contains(lower, "fallbackpathterms"),
		strings.Contains(lower, "riskpattern"),
		strings.Contains(lower, "surfacepattern"),
		strings.Contains(lower, "effectpattern"):
		return true
	case strings.Contains(text, "Term:") && (strings.Contains(text, "Weight:") || strings.Contains(text, "Lane:")):
		return true
	default:
		return false
	}
}
