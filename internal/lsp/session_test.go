package lsp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"testing"

	"github.com/dotcommander/pan/internal/config"
)

func TestSessionReusesServerAndCapturedDocuments(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	files := map[string][]byte{
		filepath.Join(root, "a.go"): []byte("package sample\nfunc Alpha() {}\n"),
		filepath.Join(root, "b.go"): []byte("package sample\nfunc Beta() {}\n"),
	}
	service := NewService(config.LspRules{}, nil)
	service.lookPath = func(string) (string, error) { return "fixture", nil }
	dials := 0
	completed := make(chan map[string]int, 4)
	opened := make(chan []DidOpenTextDocumentParams, 4)
	service.dial = func(context.Context, string) (*Client, error) {
		dials++
		client, server := net.Pipe()
		go func() {
			defer server.Close()
			counts := map[string]int{}
			documents := []DidOpenTextDocumentParams{}
			defer func() { completed <- counts; opened <- documents }()
			reader := bufio.NewReader(server)
			for {
				body, err := readAnswer(reader)
				if err != nil {
					return
				}
				var request struct {
					ID     int64           `json:"id"`
					Method string          `json:"method"`
					Params json.RawMessage `json:"params"`
				}
				if json.Unmarshal(body, &request) != nil {
					return
				}
				counts[request.Method]++
				if request.Method == "textDocument/didOpen" {
					var document DidOpenTextDocumentParams
					_ = json.Unmarshal(request.Params, &document)
					documents = append(documents, document)
				}
				if request.ID != 0 {
					result := "null"
					if request.Method == "textDocument/references" {
						result = "[]"
					}
					response := fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":%s}`, request.ID, result)
					if _, err := io.WriteString(server, fmt.Sprintf("Content-Length: %d\r\n\r\n%s", len(response), response)); err != nil {
						return
					}
				}
				if request.Method == "exit" {
					return
				}
			}
		}()
		return OverIO(client), nil
	}
	err := service.WithSession(context.Background(), root, func(path string) ([]byte, bool) {
		content, ok := files[path]
		return content, ok
	}, func(session *Session) error {
		for _, query := range []struct{ file, symbol string }{{"a.go", "Alpha"}, {"b.go", "Beta"}, {"a.go", "Alpha"}} {
			result, err := session.References(context.Background(), filepath.Join(root, query.file), 2, query.symbol)
			if err != nil || result.Result.Status != "ok" {
				return fmt.Errorf("references = %+v, %v", result, err)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	counts := <-completed
	if dials != 1 || counts["initialize"] != 1 || counts["shutdown"] != 1 || counts["textDocument/didOpen"] != 2 || counts["textDocument/references"] != 3 {
		t.Fatalf("dials = %d, method counts = %v", dials, counts)
	}
	for _, document := range <-opened {
		path := URIToPath(document.TextDocument.URI)
		if document.TextDocument.Text != string(files[path]) {
			t.Fatalf("opened %s with %q", path, document.TextDocument.Text)
		}
	}
}

func TestSessionMissingCaptureIsTypedUnavailable(t *testing.T) {
	t.Parallel()
	service := NewService(config.LspRules{}, nil)
	service.lookPath = func(string) (string, error) { return "fixture", nil }
	service.dial = func(context.Context, string) (*Client, error) {
		t.Fatal("missing capture started a server")
		return nil, nil
	}
	err := service.WithSession(context.Background(), t.TempDir(), func(string) ([]byte, bool) {
		return nil, false
	}, func(session *Session) error {
		result, err := session.Query(context.Background(), QueryRequest{Capability: CapabilityRefs, File: "missing.go"})
		if err != nil || result.Status != "unavailable" || result.Reason != ReasonFileMissing {
			t.Fatalf("missing capture = %+v, %v", result, err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
