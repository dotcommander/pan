// Package pathmatch provides doublestar-style glob matching over
// slash-separated paths: each pattern segment is a path.Match pattern and
// "**" matches zero or more whole segments.
package pathmatch

import (
	"fmt"
	"path"
	"strings"
)

// Match reports whether value matches pattern. Patterns and values are
// slash-separated paths; a malformed segment pattern never matches.
func Match(pattern, value string) bool {
	return matchSegments(strings.Split(pattern, "/"), strings.Split(value, "/"))
}

// MatchAny reports whether value matches at least one pattern.
func MatchAny(patterns []string, value string) bool {
	for _, pattern := range patterns {
		if Match(pattern, value) {
			return true
		}
	}
	return false
}

// Validate rejects patterns that can never match: empty or blank patterns and
// segments with invalid path.Match syntax.
func Validate(pattern string) error {
	if strings.TrimSpace(pattern) == "" {
		return fmt.Errorf("empty glob pattern")
	}
	for _, segment := range strings.Split(pattern, "/") {
		if _, err := path.Match(segment, ""); err != nil {
			return fmt.Errorf("invalid glob pattern %q: %w", pattern, err)
		}
	}
	return nil
}

func matchSegments(pattern, value []string) bool {
	collapsed := make([]string, 0, len(pattern))
	for _, seg := range pattern {
		if seg == "**" && len(collapsed) > 0 && collapsed[len(collapsed)-1] == "**" {
			continue
		}
		collapsed = append(collapsed, seg)
	}
	n := len(value)
	prev := make([]bool, n+1)
	curr := make([]bool, n+1)
	prev[0] = true
	for _, seg := range collapsed {
		clear(curr)
		if seg == "**" {
			curr[0] = prev[0]
			for j := 1; j <= n; j++ {
				curr[j] = prev[j] || curr[j-1]
			}
		} else {
			for j := 1; j <= n; j++ {
				if prev[j-1] {
					if matched, err := path.Match(seg, value[j-1]); err == nil && matched {
						curr[j] = true
					}
				}
			}
		}
		prev, curr = curr, prev
	}
	return prev[n]
}
