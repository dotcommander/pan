package lsp

import (
	"path/filepath"
	"strings"
)

func (s *Service) pathExcluded(root, candidate string) bool {
	if len(s.excludes) == 0 || candidate == "" {
		return false
	}
	absCandidate, err := filepath.Abs(candidate)
	if err != nil {
		return false
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return false
	}
	if s.relExcluded(absRoot, absCandidate) {
		return true
	}
	resolvedRoot, rootErr := filepath.EvalSymlinks(absRoot)
	resolvedCandidate, candErr := filepath.EvalSymlinks(absCandidate)
	if rootErr == nil && candErr == nil {
		return s.relExcluded(resolvedRoot, resolvedCandidate)
	}
	return false
}

func (s *Service) relExcluded(root, candidate string) bool {
	rel, err := filepath.Rel(root, candidate)
	if err != nil || !filepath.IsLocal(rel) {
		return false
	}
	slash := filepath.ToSlash(rel)
	for _, ex := range s.excludes {
		if slash == ex || strings.HasPrefix(slash, ex+"/") {
			return true
		}
	}
	return false
}

func filterExcludedLocations(s *Service, root string, locations []ResultLocation) []ResultLocation {
	if len(s.excludes) == 0 || len(locations) == 0 {
		return locations
	}
	kept := make([]ResultLocation, 0, len(locations))
	for _, loc := range locations {
		if s.pathExcluded(root, loc.Path) {
			continue
		}
		kept = append(kept, loc)
	}
	return kept
}
