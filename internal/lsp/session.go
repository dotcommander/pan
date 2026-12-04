package lsp

import (
	"context"
	"fmt"
	"path/filepath"
)

// SourceReader returns captured bytes for an absolute document path. A false
// result means that capture is missing, including when the live file exists.
type SourceReader func(string) ([]byte, bool)

// Session owns lazily initialized servers for one root and one operation.
// Its callback lifetime bounds all clients and opened documents.
type Session struct {
	service  *Service
	ctx      context.Context
	failures map[string]QueryResult
	root     string
	source   SourceReader
	clients  map[string]*Client
	opened   map[string]bool
	gate     chan struct{}
}

// WithSession shares each configured server until fn completes, then shuts down
// every initialized client. A nil source reads bounded live files for single queries.
func (s *Service) WithSession(ctx context.Context, root string, source SourceReader, fn func(*Session) error) error {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return fmt.Errorf("lsp: resolve root: %w", err)
	}
	session := &Session{service: s, ctx: ctx, failures: map[string]QueryResult{}, root: absRoot, source: source, clients: map[string]*Client{}, opened: map[string]bool{}, gate: make(chan struct{}, 1)}
	defer func() {
		// Shutdown has its own bounded timeout and must also run after cancellation.
		for _, client := range session.clients {
			_ = client.Shutdown(context.WithoutCancel(ctx))
		}
	}()
	return fn(session)
}

// Query answers one request with its own deadline while reusing initialized
// servers and publishing each queried document once.
func (s *Session) Query(ctx context.Context, req QueryRequest) (QueryResult, error) {
	if !isValidCapability(req.Capability) {
		return QueryResult{}, fmt.Errorf("lsp: unknown capability %q", req.Capability)
	}
	result := QueryResult{Status: "unavailable", Capability: req.Capability, Line: req.Line, Column: req.Column}
	qctx, cancel := context.WithTimeout(ctx, s.service.rules.Timeout)
	defer cancel()
	select {
	case s.gate <- struct{}{}:
		defer func() { <-s.gate }()
	case <-qctx.Done():
		return queryFailed(result, qctx.Err()), nil
	}
	absFile, err := filepath.Abs(req.File)
	if err != nil {
		return QueryResult{}, fmt.Errorf("lsp: resolve file: %w", err)
	}
	result.File = absFile
	source := s.source
	if req.hasContent {
		source = func(string) ([]byte, bool) { return req.content, true }
	}
	env, ok := s.service.resolveQueryEnv(&result, absFile, source)
	if !ok {
		return result, nil
	}
	result.Language, result.Server = env.language.Language, env.command
	if failed, ok := s.failures[env.command]; ok {
		result.Reason, result.Detail = failed.Reason, failed.Detail
		return result, nil
	}
	client := s.clients[env.command]
	if client == nil {
		// The operation context owns the process. A per-query deadline must not
		// terminate a healthy shared client when that individual query finishes.
		client, err = s.service.dial(s.ctx, env.command)
		if err != nil {
			result.Reason, result.Detail = ReasonServerStart, boundedDetail(err.Error())
			s.failures[env.command] = result
			return result, nil
		}
		s.clients[env.command] = client
		if err := client.Initialize(qctx, s.root); err != nil {
			result = queryFailed(result, err)
			s.failures[env.command] = result
			return result, nil
		}
	}
	key := env.command + "\x00" + absFile
	if !s.opened[key] {
		if err := client.DidOpen(qctx, absFile, env.language.Language, string(env.content)); err != nil {
			return queryFailed(result, err), nil
		}
		s.opened[key] = true
	}
	query := capabilityQuery{client: client, capability: req.Capability, file: absFile, line: req.Line, column: req.Column}
	if err := runCapability(qctx, &result, query); err != nil {
		return queryFailed(result, err), nil
	}
	result.Status = "ok"
	return result, nil
}
