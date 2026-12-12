package serve

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func loadDirectory(t *testing.T, dir string) (*collectionSet, func()) {
	t.Helper()
	plans, err := expandPaths([]string{dir})
	if err != nil {
		t.Fatal(err)
	}
	set := newCollectionSet()
	states, err := loadPlans(set, plans)
	if err != nil {
		t.Fatal(err)
	}
	return set, func() { states = refresh(set, plans, states) }
}

func TestDiagramRefreshErrorAndRecovery(t *testing.T) {
	for _, tc := range []struct{ name, edit, reason string }{
		{"malformed YAML", "title: [unfinished", "parse spec"},
		{"omitted phase", "title: Edited\nphases: [{name: Body}, {name: Publish}]\nloop: {body_phases: [Body]}", "Publish"},
		{"reversed phase order", "title: Edited\nphases: [{name: Build}, {name: Publish}]\nloop: {pre_phases: [Publish], body_phases: [Build]}", "before body_phases"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			name := collectionName(dir)
			file := filepath.Join(dir, name+".yaml")
			writeSpec(t, file, "Original")
			set, poll := loadDirectory(t, dir)
			route := "/" + name + "/" + name
			revision := reloadResponse(set, http.MethodGet, route, "").Header().Get("ETag")
			if err := os.WriteFile(file, []byte(tc.edit), 0o600); err != nil {
				t.Fatal(err)
			}
			poll()
			for _, path := range []string{route, "/" + name, route + ".html"} {
				response := reloadResponse(set, http.MethodHead, path, revision)
				message, err := url.PathUnescape(response.Header().Get("Pan-Refresh-Error"))
				if response.Code != http.StatusNotModified || err != nil || !strings.Contains(message, tc.reason) {
					t.Fatalf("HEAD %s = %d, refresh error %q, decode error %v", path, response.Code, message, err)
				}
				mustContain(t, servePage(set, path), "<h1>Original")
			}
			writeSpec(t, file, "Original")
			poll()
			response := reloadResponse(set, http.MethodHead, route, revision)
			if response.Code != http.StatusNotModified || response.Header().Get("Pan-Refresh-Error") != "" {
				t.Fatalf("restored diagram = %d, headers %v", response.Code, response.Header())
			}
		})
	}
}

func TestDiagramExactHTMLRoutes(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	writeSpec(t, filepath.Join(dir, "build.yaml"), "Plain build")
	writeSpec(t, filepath.Join(dir, "build.html.yaml"), "HTML build")
	set, _ := loadDirectory(t, dir)
	base := "/" + collectionName(dir) + "/build"
	for path, heading := range map[string]string{base: "Plain build", base + ".html": "HTML build", base + ".html.html": "HTML build"} {
		mustContain(t, servePage(set, path), "<h1>"+heading+" —")
	}
}

func TestLiveDiagramKeepsIdentityAfterExactRouteDisappears(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	writeSpec(t, filepath.Join(dir, "build.yaml"), "Plain build")
	exact := filepath.Join(dir, "build.html.yaml")
	writeSpec(t, exact, "HTML build")
	set, poll := loadDirectory(t, dir)
	route := "/" + collectionName(dir) + "/build.html"
	pinned := route + "?pan-spec"
	initial := reloadResponse(set, http.MethodGet, route, "")
	revision := initial.Header().Get("ETag")
	if err := os.Remove(exact); err != nil {
		t.Fatal(err)
	}
	poll()
	mustContain(t, servePage(set, route), "<h1>Plain build")
	for _, method := range []string{http.MethodHead, http.MethodGet} {
		if got := reloadResponse(set, method, pinned, revision).Code; got != http.StatusNotFound {
			t.Fatalf("%s %s after deletion = %d, want 404", method, pinned, got)
		}
	}
	mustContain(t, initial.Body.String(), pinned)
	writeSpec(t, exact, "Recovered")
	poll()
	mustContain(t, servePage(set, pinned), "<h1>Recovered")
}

func TestCollectionCollisionWarningsAndRecovery(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	writeSpec(t, filepath.Join(dir, "shared.yaml"), "Shared")
	other := filepath.Join(dir, "other.yaml")
	writeSpec(t, other, "Original")
	broken := filepath.Join(dir, "broken.yaml")
	writeSpec(t, broken, "Last valid")
	set, poll := loadDirectory(t, dir)
	base := "/" + collectionName(dir)
	if err := os.WriteFile(broken, []byte("title: [partial"), 0o600); err != nil {
		t.Fatal(err)
	}
	poll()
	collision := filepath.Join(dir, "shared.yml")
	writeSpec(t, collision, "Collision")
	writeSpec(t, other, "Edited during collision")
	poll()
	checkStatus := func(path, want string) {
		t.Helper()
		revision := reloadResponse(set, http.MethodGet, path, "").Header().Get("ETag")
		res := reloadResponse(set, http.MethodHead, path, revision)
		message, err := url.PathUnescape(res.Header().Get("Pan-Refresh-Error"))
		if res.Code != http.StatusNotModified || err != nil || (want == "" && message != "") || !strings.Contains(message, want) {
			t.Fatalf("HEAD %s = %d, warning %q (want %q), decode error %v", path, res.Code, message, want, err)
		}
	}
	paths := []string{"/", base, base + "/shared", base + "/other", base + "/broken"}
	for _, path := range paths {
		checkStatus(path, "spec collision")
	}
	mustContain(t, servePage(set, base+"/other"), "<h1>Original")
	if err := os.Remove(collision); err != nil {
		t.Fatal(err)
	}
	poll()
	for _, path := range paths[:len(paths)-1] {
		checkStatus(path, "")
	}
	checkStatus(base+"/broken", "parse spec")
	mustContain(t, servePage(set, base+"/other"), "<h1>Edited during collision")
}

func TestNewSpecIndexWarnings(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, reason string }{
		{"malformed", "parse spec"},
		{"oversized", "exceeds"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			dir := filepath.Join(root, "affected")
			other := filepath.Join(root, "other")
			for _, path := range []string{dir, other} {
				if err := os.Mkdir(path, 0o700); err != nil {
					t.Fatal(err)
				}
				writeSpec(t, filepath.Join(path, "good.yaml"), "Good")
			}
			plans, err := expandPaths([]string{dir, other})
			if err != nil {
				t.Fatal(err)
			}
			set := newCollectionSet()
			states, err := loadPlans(set, plans)
			if err != nil {
				t.Fatal(err)
			}
			file := filepath.Join(dir, "new.yaml")
			addInvalid := func() {
				t.Helper()
				if err := os.WriteFile(file, []byte("title: [partial"), 0o600); err != nil {
					t.Fatal(err)
				}
				if tc.name == "oversized" {
					if err := os.Truncate(file, (8<<20)+1); err != nil {
						t.Fatal(err)
					}
				}
			}
			revisions := map[string]string{}
			for _, path := range []string{"/", "/affected", "/affected/good", "/other"} {
				revisions[path] = reloadResponse(set, http.MethodGet, path, "").Header().Get("ETag")
			}
			poll := func(warn, repaired bool) {
				t.Helper()
				states = refresh(set, plans, states)
				for path, tag := range revisions {
					index := path == "/" || path == "/affected"
					status := http.StatusNotModified
					if repaired && index {
						status = http.StatusOK
					}
					res := reloadResponse(set, http.MethodHead, path, tag)
					message, err := url.PathUnescape(res.Header().Get("Pan-Refresh-Error"))
					if err != nil || res.Code != status || (message != "") != (warn && index) {
						t.Fatalf("HEAD %s = %d, warning %q, decode error %v", path, res.Code, message, err)
					}
					if warn && index && (!strings.Contains(message, "new.yaml") || !strings.Contains(message, tc.reason)) {
						t.Fatalf("HEAD %s warning = %q", path, message)
					}
				}
			}
			addInvalid()
			poll(true, false)
			poll(true, false)
			if err := os.Remove(file); err != nil {
				t.Fatal(err)
			}
			poll(false, false)
			addInvalid()
			poll(true, false)
			writeSpec(t, file, "Repaired")
			poll(false, true)
			mustContain(t, servePage(set, "/affected/new"), "<h1>Repaired")
		})
	}
}

func TestDiagramCardCountsCommandPhases(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	file := filepath.Join(dir, "commands.yaml")
	content := "title: Commands\ncommands: [{name: build, phases: [{name: Compile}, {name: Link}]}]\n"
	if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	set, poll := loadDirectory(t, dir)
	indexes := []string{"/", "/" + collectionName(dir)}
	for _, path := range indexes {
		mustContain(t, servePage(set, path), "2 phases")
	}
	if err := os.WriteFile(file, []byte(content+"phases: [{name: Start, kind: Boot}]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	poll()
	for _, path := range indexes {
		mustContain(t, servePage(set, path), "3 phases")
	}
}
