package retrieval

import (
	"context"
	"testing"

	"github.com/dotcommander/pan/internal/analyze"
)

func TestRouteConsumersPreserveEvidencePolicies(t *testing.T) {
	t.Parallel()
	data := []byte(`package sample
import "net/http"
func Handler(http.ResponseWriter, *http.Request) {}
func routes() {
 http.HandleFunc("GET /real", Handler)
 fake.HandleFunc("GET /lexical", Handler)
 router.Head("/head", Handler)
 router.Get("key", Handler)
}
`)
	snap := analyze.Snapshot{Files: []analyze.File{{Path: "routes.go", Language: analyze.LanguageGo}}, Captured: map[string][]byte{"routes.go": data}}
	lexical, err := Routes(context.Background(), snap)
	if err != nil {
		t.Fatal(err)
	}
	if len(lexical) != 3 || lexical[2].Method != "HEAD" {
		t.Fatalf("lexical routes = %#v", lexical)
	}
	qualified, gaps, err := TraceRoutes(context.Background(), snap)
	if err != nil || len(gaps) != 0 || len(qualified) != 1 || qualified[0].Path != "/real" {
		t.Fatalf("qualified routes = %#v, gaps = %#v, err = %v", qualified, gaps, err)
	}
}
