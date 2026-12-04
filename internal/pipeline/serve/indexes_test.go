package serve

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestIndexSnapshotsFollowSummaryChanges(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	set := newCollectionSet()
	add := func(collection string) specRef {
		file := filepath.Join(dir, collection+".yaml")
		writeSpec(t, file, "First")
		ref := specRef{collection: collection, name: "page", sourcePath: file, collectionSource: dir}
		if err := addSpecFromFile(t, set, ref); err != nil {
			t.Fatal(err)
		}
		return ref
	}
	first := add("one")
	add("two")
	root, one, two := indexForTest(t, set, ""), indexForTest(t, set, "one"), indexForTest(t, set, "two")

	body, err := os.ReadFile(first.sourcePath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(first.sourcePath, []byte(strings.Replace(string(body), "label: in", "label: out", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := addSpecFromFile(t, set, first); err != nil {
		t.Fatal(err)
	}
	if root != indexForTest(t, set, "") || one != indexForTest(t, set, "one") {
		t.Fatal("body-only change rebuilt an index")
	}

	writeSpec(t, first.sourcePath, "Updated")
	if err := addSpecFromFile(t, set, first); err != nil {
		t.Fatal(err)
	}
	var workers sync.WaitGroup
	pages := make([]*servedPage, 16)
	for i := range pages {
		workers.Go(func() {
			page, err := set.indexPage("one")
			if err != nil {
				t.Error(err)
			}
			pages[i] = page
		})
	}
	workers.Wait()
	for _, page := range pages {
		if page == nil || page == one || page != pages[0] || page.etag == one.etag {
			t.Fatal("concurrent readers did not share one updated collection page")
		}
	}
	if indexForTest(t, set, "") == root || indexForTest(t, set, "two") != two {
		t.Fatal("summary edit invalidated the wrong indexes")
	}
	set.remove(first)
	if got := indexForTest(t, set, "one"); got != nil || strings.Contains(string(indexForTest(t, set, "").body), "Updated") {
		t.Fatal("removed collection survived in an index")
	}
}

func indexForTest(t *testing.T, set *collectionSet, name string) *servedPage {
	t.Helper()
	page, err := set.indexPage(name)
	if err != nil {
		t.Fatal(err)
	}
	return page
}
