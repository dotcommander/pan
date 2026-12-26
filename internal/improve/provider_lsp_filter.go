package improve

import (
	"context"
	"path/filepath"
	"strings"

	"github.com/dotcommander/pan/internal/lsp"
)

func (r *providerReader) runSanitizedLSP(ctx context.Context, svc *lsp.Service, capability, full, rel string, line, character int) (lsp.QueryResult, error) {
	var result lsp.QueryResult
	err := svc.WithSession(ctx, r.root, nil, func(sess *lsp.Session) error {
		res, queryErr := sess.Query(ctx, lsp.QueryRequest{Capability: capability, File: full, Line: line, Column: character})
		if queryErr != nil {
			return queryErr
		}
		if res.File != "" {
			res.File = rel
		}
		if len(res.Locations) > 0 {
			res.Locations = r.sanitizeLSPLocations(res.Locations)
		}
		if capability == lsp.CapabilityHover && res.Hover != nil {
			if !r.hoverTargetAllowed(ctx, sess, full, line, character) {
				res.Hover = nil
			}
		}
		result = res
		return nil
	})
	return result, err
}

func (r *providerReader) sanitizeLSPLocations(locations []lsp.ResultLocation) []lsp.ResultLocation {
	kept := make([]lsp.ResultLocation, 0, len(locations))
	for _, loc := range locations {
		relLoc, err := filepath.Rel(r.root, loc.Path)
		if err != nil {
			continue
		}
		_, slash, err := r.path(filepath.ToSlash(relLoc))
		if err != nil {
			continue
		}
		loc.Path = slash
		kept = append(kept, loc)
	}
	return kept
}

func (r *providerReader) hoverTargetAllowed(ctx context.Context, sess *lsp.Session, full string, line, character int) bool {
	defRes, defErr := sess.Query(ctx, lsp.QueryRequest{Capability: lsp.CapabilityDef, File: full, Line: line, Column: character})
	if defErr != nil || defRes.Status != "ok" {
		return false
	}
	for _, loc := range defRes.Locations {
		if deniedProviderPath(filepath.ToSlash(loc.Path)) {
			return false
		}
		relLoc, relErr := filepath.Rel(r.root, loc.Path)
		if relErr == nil && relLoc != parentDir && !strings.HasPrefix(relLoc, parentDir+string(filepath.Separator)) {
			if _, _, pathErr := r.path(filepath.ToSlash(relLoc)); pathErr != nil {
				return false
			}
		}
	}
	return true
}

func (r *providerReader) scrubDiagnosticOutput(text string) string {
	if text == "" {
		return ""
	}
	rootPrefix := r.root + string(filepath.Separator)
	lines := strings.Split(text, "\n")
	kept := make([]string, 0, len(lines))
	for _, line := range lines {
		if line == "" {
			continue
		}
		scrubbed, ok := r.scrubDiagnosticLine(line, rootPrefix)
		if !ok {
			continue
		}
		kept = append(kept, scrubbed)
	}
	return strings.Join(kept, "\n")
}

func (r *providerReader) scrubDiagnosticLine(line, rootPrefix string) (string, bool) {
	if lineContainsDeniedToken(line) {
		return "", false
	}
	trimmed := strings.TrimSpace(line)
	hasRoot := strings.HasPrefix(trimmed, rootPrefix)
	candidate := trimmed
	if hasRoot {
		candidate = strings.TrimPrefix(trimmed, rootPrefix)
	}
	pathPart, rest, hasColon := splitDiagnosticPath(candidate)
	if !hasColon {
		return line, true
	}
	if !hasRoot && !strings.ContainsAny(pathPart, `/\`) && !strings.HasSuffix(pathPart, ".go") {
		return line, true
	}
	_, slash, err := r.path(filepath.ToSlash(pathPart))
	if err != nil {
		return "", false
	}
	return slash + ":" + rest, true
}

func splitDiagnosticPath(s string) (pathPart, rest string, ok bool) {
	start := 0
	if len(s) >= 3 && s[1] == ':' && (s[2] == '\\' || s[2] == '/') {
		start = 2
	}
	idx := strings.IndexByte(s[start:], ':')
	if idx < 0 {
		return "", "", false
	}
	cut := start + idx
	return s[:cut], s[cut+1:], true
}

func lineContainsDeniedToken(line string) bool {
	for _, field := range strings.Fields(line) {
		token := strings.Trim(field, "\"'`,;()[]{}<>")
		if token == "" {
			continue
		}
		for _, sub := range strings.Split(token, ":") {
			if sub == "" {
				continue
			}
			if deniedProviderPath(filepath.ToSlash(sub)) {
				return true
			}
		}
	}
	return false
}
