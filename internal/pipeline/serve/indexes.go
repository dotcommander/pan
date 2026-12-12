package serve

import (
	"bytes"
	"sort"
	"strings"
	"sync"

	"github.com/dotcommander/pan/internal/pipeline/render"
	"github.com/dotcommander/pan/internal/pipeline/spec"
)

// Called with cs.mu held. The empty route is the root index.
func (cs *collectionSet) invalidateIndexes(collection string) {
	delete(cs.indexes, "")
	delete(cs.indexes, collection)
}

func (cs *collectionSet) specPage(collection, name string) *servedPage {
	cs.mu.RLock()
	defer cs.mu.RUnlock()
	c := cs.collections[collection]
	if c == nil || c.specs[name] == nil {
		return nil
	}
	page := c.specs[name].page
	if message := cs.discoveryErrors[collection]; message != "" {
		return page.withRefreshError(encodeRefreshError(message))
	}
	return page
}

func (c *loadedCollection) summary(name string) spec.CollectionSummary {
	summaries := make([]spec.Summary, 0, len(c.specs))
	for _, loaded := range c.specs {
		summaries = append(summaries, loaded.summary)
	}
	sort.Slice(summaries, func(i, j int) bool { return summaries[i].Basename < summaries[j].Basename })
	return spec.CollectionSummary{Name: name, SourcePath: c.sourcePath, Specs: summaries}
}

// Called with cs.mu held. Discovery failures take precedence until the
// collection can be listed again. Only indexes report specs without a page.
func (cs *collectionSet) indexError(name string) string {
	var messages []string
	for collection, message := range cs.discoveryErrors {
		if name == "" || name == collection {
			messages = append(messages, message)
		}
	}
	sort.Strings(messages)
	firstUnloaded := len(messages)
	for ref, message := range cs.unloadedErrors {
		if (name == "" || name == ref.collection) && cs.discoveryErrors[ref.collection] == "" {
			messages = append(messages, ref.collection+": "+message)
		}
	}
	if len(messages) == 0 {
		return ""
	}
	sort.Strings(messages[firstUnloaded:])
	return encodeRefreshError(strings.Join(messages, "; "))
}

func (cs *collectionSet) indexPage(name string) (*servedPage, error) {
	cs.mu.Lock()
	warning := cs.indexError(name)
	if name != "" {
		c := cs.collections[name]
		if c == nil {
			cs.mu.Unlock()
			return nil, nil
		}
		// Preserve the single-spec alias even when only the diagram body changed.
		if only := c.specs[name]; len(c.specs) == 1 && only != nil {
			page := only.page.withRefreshError(warning)
			cs.mu.Unlock()
			return page, nil
		}
	}
	load := cs.indexes[name]
	if load == nil {
		load = cs.indexSnapshot(name)
		cs.indexes[name] = load
	}
	cs.mu.Unlock()
	page, err := load()
	return page.withRefreshError(warning), err
}

// Capture summaries under the collection lock. Render each snapshot once,
// outside the lock, so updates can publish while an earlier request is rendering.
func (cs *collectionSet) indexSnapshot(name string) func() (*servedPage, error) {
	var draw func(*bytes.Buffer) error
	if name == "" {
		collections := make([]spec.CollectionSummary, 0, len(cs.collections))
		for key, c := range cs.collections {
			collections = append(collections, c.summary(key))
		}
		sort.Slice(collections, func(i, j int) bool { return collections[i].Name < collections[j].Name })
		draw = func(out *bytes.Buffer) error { return render.Index(collections, out) }
	} else {
		collection := cs.collections[name].summary(name)
		draw = func(out *bytes.Buffer) error { return render.Collection(collection, out) }
	}
	return sync.OnceValues(func() (*servedPage, error) {
		var out bytes.Buffer
		if err := draw(&out); err != nil {
			return nil, err
		}
		return newServedPage(out.Bytes(), ""), nil
	})
}
