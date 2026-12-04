package serve

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLiveReloadRevisionsFollowRenderedPages(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	first := filepath.Join(dir, "first.yaml")
	writeSpec(t, first, "First")
	writeSpec(t, filepath.Join(dir, "second.yaml"), "Second")
	plans, err := expandPaths([]string{dir})
	if err != nil {
		t.Fatal(err)
	}
	set := newCollectionSet()
	states, err := loadPlans(set, plans)
	if err != nil {
		t.Fatal(err)
	}
	collection := "/" + collectionName(dir)
	paths := []string{"/", collection, collection + "/first", collection + "/first.html"}
	revisions := make(map[string]string)
	for _, path := range paths {
		response := reloadResponse(set, http.MethodGet, path, "")
		if response.Code != http.StatusOK {
			t.Fatalf("GET %s status = %d", path, response.Code)
		}
		revision := response.Header().Get("ETag")
		if revision == "" {
			t.Fatalf("GET %s has no revision", path)
		}
		mustContain(t, response.Body.String(), fmt.Sprintf("const revision = %q;", revision))
		if response.Header().Get("Cache-Control") != "no-cache" {
			t.Fatalf("GET %s permits stale caching", path)
		}
		revisions[path] = revision
		unchanged := reloadResponse(set, http.MethodHead, path, revision)
		if unchanged.Code != http.StatusNotModified || unchanged.Body.Len() != 0 {
			t.Fatalf("unchanged HEAD %s = %d, %d body bytes", path, unchanged.Code, unchanged.Body.Len())
		}
	}

	writeSpec(t, first, "Changed title")
	states = refresh(set, plans, states)
	for _, path := range paths {
		changed := reloadResponse(set, http.MethodHead, path, revisions[path])
		if changed.Code != http.StatusOK || changed.Body.Len() != 0 {
			t.Fatalf("changed HEAD %s = %d, %d body bytes", path, changed.Code, changed.Body.Len())
		}
		if got := changed.Header().Get("ETag"); got == "" || got == revisions[path] {
			t.Fatalf("HEAD %s revision did not change", path)
		}
		latest := reloadResponse(set, http.MethodGet, path, "")
		mustContain(t, latest.Body.String(), "Changed title")
		if latest.Header().Get("ETag") != changed.Header().Get("ETag") {
			t.Fatalf("HEAD and GET %s disagree about the revision", path)
		}
	}

	lastGood := reloadResponse(set, http.MethodGet, collection+"/first", "").Header().Get("ETag")
	if err := os.WriteFile(first, []byte("title: [partial"), 0o600); err != nil {
		t.Fatal(err)
	}
	states = refresh(set, plans, states)
	if got := reloadResponse(set, http.MethodHead, collection+"/first", lastGood).Code; got != http.StatusNotModified {
		t.Fatalf("partial write discarded the last good revision, status = %d", got)
	}
	if err := os.Remove(first); err != nil {
		t.Fatal(err)
	}
	_ = refresh(set, plans, states)
	deleted := reloadResponse(set, http.MethodHead, collection+"/first", lastGood)
	if deleted.Code != http.StatusNotFound {
		t.Fatalf("deleted page HEAD = %d", deleted.Code)
	}

	writeSpec(t, first, "Changed title")
	_ = refresh(set, plans, states)
	restored := reloadResponse(set, http.MethodHead, collection+"/first", lastGood)
	if restored.Code != http.StatusNotModified {
		t.Fatalf("restoring identical content changed the revision: %d", restored.Code)
	}
}

func TestLiveReloadSingleSpecAlias(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "only.yaml")
	writeSpec(t, path, "Only")
	plans, err := expandPaths([]string{path})
	if err != nil {
		t.Fatal(err)
	}
	set := newCollectionSet()
	states, err := loadPlans(set, plans)
	if err != nil {
		t.Fatal(err)
	}
	initial := reloadResponse(set, http.MethodGet, "/only", "")
	revision := initial.Header().Get("ETag")
	for _, alias := range []string{"/only", "/only.html", "/only/only"} {
		response := reloadResponse(set, http.MethodHead, alias, revision)
		if response.Code != http.StatusNotModified {
			t.Fatalf("HEAD %s = %d, want unchanged alias", alias, response.Code)
		}
	}
	writeSpec(t, path, "Updated")
	_ = refresh(set, plans, states)
	response := reloadResponse(set, http.MethodGet, "/only.html", revision)
	if response.Code != http.StatusOK || response.Header().Get("ETag") == revision {
		t.Fatal("single-spec alias retained its old revision")
	}
	mustContain(t, response.Body.String(), "Updated")
	if strings.Count(response.Body.String(), "const revision = ") != 1 {
		t.Fatal("served page must contain exactly one reload script")
	}
}

func reloadResponse(set *collectionSet, method, path, revision string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, nil)
	if revision != "" {
		request.Header.Set("If-None-Match", revision)
	}
	response := httptest.NewRecorder()
	makeHandler(set).ServeHTTP(response, request)
	return response
}

func TestServedLinksEscapeEachRouteSegment(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	file := filepath.Join(dir, "pipeline.yaml")
	writeSpec(t, file, "Reserved route")
	set := newCollectionSet()
	if err := addSpecFromFile(t, set, specRef{collection: "tools#1", name: "build?50%", sourcePath: file, collectionSource: dir}); err != nil {
		t.Fatal(err)
	}
	const collection = "/tools%231"
	const path = collection + "/build%3F50%25"
	mustContain(t, servePage(set, "/"), `href="`+collection+`"`)
	for _, index := range []string{"/", collection} {
		mustContain(t, servePage(set, index), `href="`+path+`"`)
	}
	mustContain(t, servePage(set, path), "<h1>Reserved route")
}
