package serve

import (
	"bytes"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/dotcommander/pan/internal/pipeline/render"
	"github.com/dotcommander/pan/internal/pipeline/spec"
)

var errSpecCollision = errors.New("spec collision")

type collectionPlan struct {
	name, sourcePath string
	specs            []specFile
}

type specFile struct{ basename, path string }

type specRef struct{ collection, name, sourcePath, collectionSource string }

type loadedSpec struct {
	summary spec.Summary
	page    *servedPage
}

type loadedCollection struct {
	sourcePath string
	specs      map[string]*loadedSpec
}

type collectionSet struct {
	mu              sync.RWMutex
	collections     map[string]*loadedCollection
	indexes         map[string]func() (*servedPage, error)
	discoveryErrors map[string]string
	unloadedErrors  map[specRef]string
}

func newCollectionSet() *collectionSet {
	return &collectionSet{collections: make(map[string]*loadedCollection), indexes: make(map[string]func() (*servedPage, error))}
}

func (cs *collectionSet) add(ref specRef, data []byte) error {
	s, err := spec.LoadReader(ref.sourcePath, bytes.NewReader(data))
	if err != nil {
		return fmt.Errorf("load %s: %w", ref.sourcePath, err)
	}
	html, err := render.ToBytes(s, spec.ProjectRootForSpec(s, ref.sourcePath, ""))
	if err != nil {
		return fmt.Errorf("render %s: %w", ref.sourcePath, err)
	}
	summary := s.AsSummary(ref.sourcePath, ref.collection, ref.name)
	loaded := &loadedSpec{summary: summary, page: newServedPage(html, summary.URL()+"?pan-spec")}
	cs.mu.Lock()
	defer cs.mu.Unlock()
	collection := cs.collections[ref.collection]
	if collection == nil {
		collection = &loadedCollection{sourcePath: ref.collectionSource, specs: make(map[string]*loadedSpec)}
		cs.collections[ref.collection] = collection
	}
	if old := collection.specs[ref.name]; old == nil || old.summary != loaded.summary {
		cs.invalidateIndexes(ref.collection)
	}
	delete(cs.unloadedErrors, ref)
	collection.specs[ref.name] = loaded
	return nil
}

func (cs *collectionSet) markRefreshError(ref specRef, err error) {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	collection := cs.collections[ref.collection]
	if collection == nil || collection.specs[ref.name] == nil {
		// No last good page: retain the notice until add or remove, even
		// when the watcher skips an unchanged failed fingerprint.
		if cs.unloadedErrors == nil {
			cs.unloadedErrors = make(map[specRef]string)
		}
		cs.unloadedErrors[ref] = err.Error()
		return
	}
	entry := collection.specs[ref.name]
	entry.page = entry.page.withRefreshError(encodeRefreshError(err.Error()))
}

func encodeRefreshError(message string) string {
	return url.PathEscape(fmt.Sprintf("%.512s", message))
}

func (cs *collectionSet) remove(ref specRef) {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	delete(cs.unloadedErrors, ref)
	collection := cs.collections[ref.collection]
	if collection == nil || collection.specs[ref.name] == nil {
		return
	}
	delete(collection.specs, ref.name)
	cs.invalidateIndexes(ref.collection)
	if len(collection.specs) == 0 {
		delete(cs.collections, ref.collection)
	}
}

func expandPaths(paths []string) ([]collectionPlan, error) {
	plans := make([]collectionPlan, 0, len(paths))
	seen := map[string]string{}
	for _, path := range paths {
		info, err := os.Stat(path)
		if err != nil {
			return nil, fmt.Errorf("path not found: %s", path)
		}
		plan, err := planPath(path, info.IsDir())
		if err != nil {
			return nil, err
		}
		if prior := seen[plan.name]; prior != "" {
			return nil, fmt.Errorf("collection name collision %q: %s and %s", plan.name, prior, path)
		}
		seen[plan.name] = path
		plans = append(plans, plan)
	}
	return plans, nil
}

func planPath(path string, isDir bool) (collectionPlan, error) {
	if !isDir {
		name := basename(path)
		return collectionPlan{name: name, sourcePath: path, specs: []specFile{{basename: name, path: path}}}, nil
	}
	return directoryPlan(path)
}

func directoryPlan(path string) (collectionPlan, error) {
	files, err := yamlFiles(path)
	if err != nil {
		return collectionPlan{}, err
	}
	if len(files) == 0 {
		return collectionPlan{}, fmt.Errorf("no *.yaml or *.yml files in %s", path)
	}
	plan := collectionPlan{name: collectionName(path), sourcePath: path}
	plan.specs, err = collectionFiles(plan.name, files)
	return plan, err
}

func collectionFiles(collection string, files []string) ([]specFile, error) {
	specs := make([]specFile, 0, len(files))
	seen := map[string]string{}
	for _, file := range files {
		name := basename(file)
		if prior := seen[name]; prior != "" {
			return nil, fmt.Errorf("%w in collection %q: %s and %s", errSpecCollision, collection, prior, file)
		}
		seen[name] = file
		specs = append(specs, specFile{basename: name, path: file})
	}
	return specs, nil
}

func yamlFiles(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	files := make([]string, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() && entry.Type()&os.ModeSymlink == 0 && isYAML(entry.Name()) {
			files = append(files, filepath.Join(dir, entry.Name()))
		}
	}
	sort.Strings(files)
	return files, nil
}

func isYAML(name string) bool {
	extension := strings.ToLower(filepath.Ext(name))
	return extension == ".yaml" || extension == ".yml"
}
func basename(path string) string { return strings.TrimSuffix(filepath.Base(path), filepath.Ext(path)) }
func collectionName(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = filepath.Clean(path)
	}
	name := filepath.Base(abs)
	if name == "data" {
		name = filepath.Base(filepath.Dir(abs))
	}
	if name == "." || name == string(filepath.Separator) || name == "" {
		return "root"
	}
	return name
}
