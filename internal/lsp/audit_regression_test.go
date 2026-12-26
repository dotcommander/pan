package lsp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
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

func TestLSPServiceQueryHonorsExcludes(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	privDir := filepath.Join(root, "private")
	if err := os.MkdirAll(privDir, 0o755); err != nil {
		t.Fatal(err)
	}
	privFile := filepath.Join(privDir, "secret.go")
	pubFile := filepath.Join(root, "public.go")
	for p, body := range map[string]string{privFile: "package p\n", pubFile: "package p\n"} {
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s := NewService(config.LspRules{}, []string{"private"})
	res, err := s.Query(context.Background(), root, QueryRequest{Capability: CapabilityDef, File: privFile})
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != "unavailable" || res.Reason != ReasonFileMissing {
		t.Fatalf("excluded target Query = %+v, want unavailable/file_missing", res)
	}
	filtered := filterExcludedLocations(s, root, []ResultLocation{{Path: privFile}, {Path: pubFile}})
	if len(filtered) != 1 || filtered[0].Path != pubFile {
		t.Fatalf("filterExcludedLocations = %+v, want [%s]", filtered, pubFile)
	}
}

func TestClientHandlesStringServerRequestIDDuringBlockedWrite(t *testing.T) {
	t.Parallel()
	clientConn, serverConn := net.Pipe()
	c := OverIO(clientConn)
	t.Cleanup(func() { _ = serverConn.Close(); _ = c.Shutdown(context.Background()) })

	replyCh := make(chan string, 1)
	errCh := make(chan error, 1)
	go func() {
		// Send a server-initiated request with a string ID before draining client's write.
		req := `{"jsonrpc":"2.0","id":"req-uuid-1","method":"window/workDoneProgress/create","params":{}}`
		if _, err := fmt.Fprintf(serverConn, "Content-Length: %d\r\n\r\n%s", len(req), req); err != nil {
			errCh <- err
			return
		}
		br := bufio.NewReader(serverConn)
		gotDef := false
		gotReply := false
		for !gotDef || !gotReply {
			cl := 0
			for {
				line, err := br.ReadString('\n')
				if err != nil {
					errCh <- err
					return
				}
				line = strings.TrimSpace(line)
				if line == "" {
					break
				}
				if strings.HasPrefix(strings.ToLower(line), "content-length:") {
					cl, _ = strconv.Atoi(strings.TrimSpace(strings.SplitN(line, ":", 2)[1]))
				}
			}
			body := make([]byte, cl)
			if _, err := io.ReadFull(br, body); err != nil {
				errCh <- err
				return
			}
			var msg struct {
				ID     json.RawMessage `json:"id"`
				Method string          `json:"method"`
			}
			_ = json.Unmarshal(body, &msg)
			if msg.Method == "textDocument/definition" {
				resp := fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"result":[]}`, string(msg.ID))
				_, _ = fmt.Fprintf(serverConn, "Content-Length: %d\r\n\r\n%s", len(resp), resp)
				gotDef = true
				continue
			}
			if string(msg.ID) == `"req-uuid-1"` {
				replyCh <- string(body)
				gotReply = true
			}
		}
	}()

	// Trigger a definition request concurrently with the string-ID server request.
	if _, err := c.Definition(context.Background(), "/tmp/a.go", 0, 0); err != nil {
		t.Fatalf("Definition failed after string-ID server request: %v", err)
	}
	select {
	case reply := <-replyCh:
		if !strings.Contains(reply, `"id":"req-uuid-1"`) || !strings.Contains(reply, `"result":null`) {
			t.Fatalf("unexpected reply to string-ID server request: %s", reply)
		}
	case err := <-errCh:
		t.Fatalf("server loop failed: %v", err)
	}
}
