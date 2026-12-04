package ranking

import (
	"io/fs"
	"path/filepath"
	"sort"
	"time"
)

// goInventory keeps captured files, directories, and directory entries ordered
// once per request. Consumers share these immutable projections.
type goInventory struct {
	files    []string
	ordered  []string
	absolute []string
	entries  map[string]goInventoryEntry
	children map[string][]fs.DirEntry
}

func (s *GoSource) initInventory() {
	index := &goInventory{entries: make(map[string]goInventoryEntry), children: make(map[string][]fs.DirEntry)}
	index.entries["."] = goInventoryEntry{name: filepath.Base(s.Root), dir: true}
	addDir := func(path string) {
		for path != "." {
			index.entries[path] = goInventoryEntry{name: filepath.Base(path), dir: true}
			path = filepath.ToSlash(filepath.Dir(path))
		}
	}
	if s.inventory != nil {
		for path, size := range s.inventory {
			index.files = append(index.files, path)
			index.entries[path] = goInventoryEntry{name: filepath.Base(path), size: size}
			addDir(filepath.ToSlash(filepath.Dir(path)))
		}
		for _, dir := range s.snap.Directories {
			if !goPathExcluded(dir + "/_") {
				addDir(dir)
			}
		}
	} else {
		for _, file := range s.snap.Files {
			index.files = append(index.files, file.Path)
			index.entries[file.Path] = goInventoryEntry{name: filepath.Base(file.Path), size: file.Size}
			addDir(filepath.ToSlash(filepath.Dir(file.Path)))
		}
	}
	sort.Strings(index.files)
	for path := range index.entries {
		if path != "." {
			index.ordered = append(index.ordered, path)
		}
	}
	sort.Strings(index.ordered)
	for _, path := range index.ordered {
		index.absolute = append(index.absolute, filepath.Join(s.Root, path))
		parent := filepath.ToSlash(filepath.Dir(path))
		index.children[parent] = append(index.children[parent], index.entries[path])
	}
	s.index = index
}

// Glob matches captured files and directories. Results use the pattern's
// absolute or relative form and lexical ordering, as filepath.Glob does.
func (s *GoSource) Glob(pattern string) ([]string, error) {
	if _, err := filepath.Match(pattern, ""); err != nil {
		return nil, err
	}
	absolute := filepath.IsAbs(pattern)
	var matches []string
	for i, path := range s.index.ordered {
		candidate := filepath.FromSlash(path)
		if absolute {
			candidate = s.index.absolute[i]
		}
		matched, err := filepath.Match(pattern, candidate)
		if err != nil {
			return nil, err
		}
		if matched {
			matches = append(matches, candidate)
		}
	}
	root := "."
	if absolute {
		root = s.Root
	}
	if matched, _ := filepath.Match(pattern, root); matched {
		matches = append(matches, root)
		sort.Strings(matches)
	}
	return matches, nil
}

// Exists reports whether a path belongs to the captured file or directory set.
func (s *GoSource) Exists(path string) bool {
	rel, err := s.relative(path)
	if err != nil {
		return false
	}
	_, ok := s.index.entries[rel]
	return ok
}

// ReadDir returns the source-owned, name-ordered entries of a captured directory.
// Callers must not modify the returned slice.
func (s *GoSource) ReadDir(path string) ([]fs.DirEntry, error) {
	rel, err := s.relative(path)
	if err != nil {
		return nil, err
	}
	entry, ok := s.index.entries[rel]
	if !ok {
		return nil, &fs.PathError{Op: "readdir", Path: path, Err: fs.ErrNotExist}
	}
	if !entry.dir {
		return nil, &fs.PathError{Op: "readdir", Path: path, Err: fs.ErrInvalid}
	}
	return s.index.children[rel], nil
}

type goInventoryEntry struct {
	name string
	dir  bool
	size int64
}

func (e goInventoryEntry) Name() string { return e.name }
func (e goInventoryEntry) IsDir() bool  { return e.dir }
func (e goInventoryEntry) Type() fs.FileMode {
	if e.dir {
		return fs.ModeDir
	}
	return 0
}
func (e goInventoryEntry) Info() (fs.FileInfo, error) { return goInventoryInfo{e}, nil }

type goInventoryInfo struct{ goInventoryEntry }

func (e goInventoryInfo) Size() int64        { return e.size }
func (e goInventoryInfo) Mode() fs.FileMode  { return e.Type() | 0444 }
func (e goInventoryInfo) ModTime() time.Time { return time.Time{} }
func (e goInventoryInfo) Sys() any           { return nil }
