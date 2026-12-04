package lsp

import (
	"context"
	"path/filepath"
	"strings"
)

// ReferenceResult is a bounded semantic reference query. Result keeps the
// typed unavailable contract used by Query; TestOnly requires a complete answer.
type ReferenceResult struct {
	Result   QueryResult
	TestOnly bool
}

// References resolves identifier references using a single owned session.
func (s *Service) References(ctx context.Context, root, file string, line int, identifier string) (ReferenceResult, error) {
	var result ReferenceResult
	err := s.WithSession(ctx, root, nil, func(session *Session) error {
		var err error
		result, err = session.References(ctx, file, line, identifier)
		return err
	})
	return result, err
}

// References resolves positions from the same document bytes used for didOpen.
func (s *Session) References(ctx context.Context, file string, line int, identifier string) (ReferenceResult, error) {
	absFile, err := filepath.Abs(file)
	if err != nil {
		return ReferenceResult{}, err
	}
	base := QueryResult{Status: "unavailable", Capability: CapabilityRefs, File: absFile}
	env, ok := s.service.resolveQueryEnv(&base, absFile, s.source)
	if !ok {
		return ReferenceResult{Result: base}, nil
	}
	content := env.content
	zeroLine, column, err := SourcePositionBytes(content, line, identifier)
	if err != nil {
		return ReferenceResult{}, err
	}
	result, err := s.Query(ctx, QueryRequest{Capability: CapabilityRefs, File: absFile, Line: zeroLine, Column: column, content: content, hasContent: true})
	if err != nil {
		return ReferenceResult{}, err
	}
	answer := ReferenceResult{Result: result}
	if len(result.Locations) == 0 || len(result.Truncations) > 0 {
		return answer, nil
	}
	for _, ref := range result.Locations {
		if !strings.HasSuffix(ref.Path, "_test.go") {
			return answer, nil
		}
	}
	answer.TestOnly = true
	return answer, nil
}
