package lsp

import (
	"bufio"
	"context"
	"io"
	"testing"

	"github.com/dotcommander/pan/internal/config"
)

func TestSessionQueryEvictsDeadClient(t *testing.T) {
	t.Parallel()
	s := NewService(config.LspRules{}, nil)
	s.dial = func(ctx context.Context, command string) (*Client, error) {
		return nil, context.DeadlineExceeded
	}
	r, w := io.Pipe()
	client := newClient(context.Background(), bufio.NewReader(r), w, w, func(context.Context) error { return nil }, TransportOptions{})
	_ = w.Close()
	<-client.done
	sess := &Session{
		service:  s,
		ctx:      context.Background(),
		failures: map[string]QueryResult{},
		root:     t.TempDir(),
		clients:  map[string]*Client{"fake-lsp": client},
		opened:   map[string]bool{"fake-lsp\x00/tmp/a.go": true, "other\x00/tmp/b.go": true},
		restarts: map[string]int{},
		gate:     make(chan struct{}, 1),
	}
	// Evicting a dead client removes it from s.clients and clears only its opened keys.
	sess.evictIfDead("fake-lsp", client, context.Background(), ErrServerDied)
	if _, ok := sess.clients["fake-lsp"]; ok {
		t.Fatal("expected dead client to be evicted from s.clients")
	}
	if sess.opened["fake-lsp\x00/tmp/a.go"] {
		t.Fatal("expected opened entry for evicted client to be cleared")
	}
	if !sess.opened["other\x00/tmp/b.go"] {
		t.Fatal("expected other client opened entry to remain")
	}
}
