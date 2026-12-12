package serve

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"fmt"
	"net/http"
	"strings"
)

func makeHandler(set *collectionSet) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		path := strings.Trim(r.URL.Path, "/")
		page, err := set.pageForPath(path, r.URL.Query().Has("pan-spec"))
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if page == nil {
			http.NotFound(w, r)
			return
		}
		writeHTML(w, r, page)
	}
}

func (cs *collectionSet) pageForPath(path string, exactSpec bool) (*servedPage, error) {
	if exactSpec {
		collection, name, _ := strings.Cut(path, "/")
		return cs.specPage(collection, name), nil
	}
	page, err := cs.navigationPage(path)
	if alias, ok := strings.CutSuffix(path, ".html"); ok && page == nil && err == nil {
		return cs.navigationPage(alias)
	}
	return page, err
}

func (cs *collectionSet) navigationPage(path string) (*servedPage, error) {
	collection, name, hasName := strings.Cut(path, "/")
	if hasName {
		return cs.specPage(collection, name), nil
	}
	return cs.indexPage(collection)
}

type servedPage struct {
	body         []byte
	etag         string
	refreshError string
}

func newServedPage(html []byte, specURL string) *servedPage {
	digest := sha256.New()
	fmt.Fprintln(digest, specURL)
	digest.Write(html)
	etag := fmt.Sprintf(`"%x"`, digest.Sum(nil))
	script := fmt.Sprintf(liveReloadScript, etag, specURL, liveReloadJS)
	return &servedPage{
		body: bytes.Replace(html, []byte("</body>"), []byte(script+"</body>"), 1),
		etag: etag,
	}
}

func (p *servedPage) withRefreshError(message string) *servedPage {
	if p == nil || message == "" {
		return p
	}
	page := *p
	page.refreshError = message
	return &page
}

func writeHTML(w http.ResponseWriter, r *http.Request, page *servedPage) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("ETag", page.etag)
	if page.refreshError != "" {
		w.Header().Set("Pan-Refresh-Error", page.refreshError)
	}
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		for _, candidate := range strings.Split(r.Header.Get("If-None-Match"), ",") {
			candidate = strings.TrimSpace(candidate)
			if candidate == "*" || strings.TrimPrefix(candidate, "W/") == page.etag {
				w.WriteHeader(http.StatusNotModified)
				return
			}
		}
	}
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(page.body)
}

//go:embed live_reload.js
var liveReloadJS string

const liveReloadScript = `<script>
(() => {
  const revision = %q;
  const specURL = %q;
%s})();
</script>
`
