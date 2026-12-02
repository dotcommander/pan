package serve

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"net/http"
	"strings"
)

func makeHandler(set *collectionSet) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		path := strings.Trim(strings.TrimSuffix(r.URL.Path, ".html"), "/")
		var page *servedPage
		var err error
		parts := strings.Split(path, "/")
		switch len(parts) {
		case 1:
			page, err = set.indexPage(parts[0])
		case 2:
			page = set.specPage(parts[0], parts[1])
		}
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

type servedPage struct {
	body []byte
	etag string
}

func newServedPage(html []byte) *servedPage {
	etag := fmt.Sprintf(`"%x"`, sha256.Sum256(html))
	script := fmt.Sprintf(liveReloadScript, etag)
	return &servedPage{
		body: bytes.Replace(html, []byte("</body>"), []byte(script+"</body>"), 1),
		etag: etag,
	}
}

func writeHTML(w http.ResponseWriter, r *http.Request, page *servedPage) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("ETag", page.etag)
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

const liveReloadScript = `<script>
(() => {
  const revision = %q;
  let stopped = false;
  let missingNotice = null;
  let timer;
  let request = null;
  async function check() {
    request = new AbortController();
    const timeout = setTimeout(() => request.abort(), 5000);
    try {
      const response = await fetch(location.href, {
        method: 'HEAD', cache: 'no-store',
        headers: { 'If-None-Match': revision }, signal: request.signal
      });
      if (stopped) return;
      if (response.status === 404) {
        if (!missingNotice) {
          missingNotice = document.createElement('p');
          missingNotice.setAttribute('role', 'status');
          document.body.prepend(missingNotice);
          missingNotice.textContent = 'Source missing. Showing the last available page while waiting for it to return.';
        }
      } else if (response.status === 304 || (response.ok && response.headers.has('ETag'))) {
        missingNotice?.remove();
        missingNotice = null;
        if (response.ok && response.headers.get('ETag') !== revision) {
          stopped = true;
          location.reload();
        }
      }
    } catch (_) {
      // Retry transient connection failures after the server becomes available.
    } finally {
      clearTimeout(timeout);
      request = null;
      if (!stopped) timer = setTimeout(check, 1000);
    }
  }
  window.addEventListener('pagehide', () => {
    stopped = true;
    clearTimeout(timer);
    request?.abort();
  });
  window.addEventListener('pageshow', event => {
    if (event.persisted) {
      stopped = false;
      if (!request) timer = setTimeout(check, 1000);
    }
  });
  timer = setTimeout(check, 1000);
})();
</script>
`
