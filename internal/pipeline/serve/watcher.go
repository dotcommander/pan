package serve

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type fileState struct {
	ref         specRef
	fingerprint [sha256.Size]byte
	readFailed  bool
}

func loadPlans(set *collectionSet, plans []collectionPlan) (map[string]fileState, error) {
	current := make(map[string]fileState)
	for _, plan := range plans {
		for _, file := range plan.specs {
			absolute, err := filepath.Abs(file.path)
			if err != nil {
				absolute = file.path
			}
			data, err := readSpecFileBounded(absolute)
			if err != nil {
				return nil, fmt.Errorf("read %s: %w", absolute, err)
			}
			state := fileState{ref: specRef{collection: plan.name, name: file.basename, sourcePath: absolute, collectionSource: plan.sourcePath}, fingerprint: sha256.Sum256(data)}
			if err := set.add(state.ref, data); err != nil {
				return nil, err
			}
			current[absolute] = state
		}
	}
	return current, nil
}

func poll(ctx context.Context, set *collectionSet, plans []collectionPlan, states map[string]fileState) {
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			states = refresh(set, plans, states)
		}
	}
}

func refresh(set *collectionSet, plans []collectionPlan, states map[string]fileState) map[string]fileState {
	wanted, preserve := desiredRefs(plans)
	removeMissing(set, states, wanted, preserve)
	loadChanged(set, states, wanted)
	set.publishDiscoveryErrors(preserve)
	return states
}

// Keep discovery failures separate from per-file parse/read failures. Recovery
// can then clear a collection warning even when its files have identical bytes.
func (cs *collectionSet) publishDiscoveryErrors(failures map[string]error) {
	var messages map[string]string
	if len(failures) != 0 {
		messages = make(map[string]string, len(failures)+1)
		var root []string
		for name, err := range failures {
			message := fmt.Sprintf("%s: %s", name, err)
			messages[name] = encodeRefreshError(message)
			root = append(root, message)
		}
		sort.Strings(root)
		messages[""] = encodeRefreshError(strings.Join(root, "; "))
	}
	cs.mu.Lock()
	cs.discoveryErrors = messages
	cs.mu.Unlock()
}

func desiredRefs(plans []collectionPlan) (map[string]specRef, map[string]error) {
	wanted := make(map[string]specRef)
	preserve := make(map[string]error)
	for _, plan := range plans {
		files, err := refreshedFiles(plan)
		if err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				preserve[plan.name] = err
			}
			continue
		}
		for _, file := range files {
			absolute := absolutePath(file.path)
			wanted[absolute] = specRef{collection: plan.name, name: file.basename, sourcePath: absolute, collectionSource: plan.sourcePath}
		}
	}
	return wanted, preserve
}

func refreshedFiles(plan collectionPlan) ([]specFile, error) {
	info, err := os.Stat(plan.sourcePath)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return plan.specs, nil
	}
	paths, err := yamlFiles(plan.sourcePath)
	if err != nil {
		return nil, err
	}
	// A successful empty listing confirms absence; a discovery error does not.
	return collectionFiles(plan.name, paths)
}

func removeMissing(set *collectionSet, states map[string]fileState, wanted map[string]specRef, preserve map[string]error) {
	for path, old := range states {
		if preserve[old.ref.collection] != nil {
			continue
		}
		if _, ok := wanted[path]; !ok {
			set.remove(old.ref)
			delete(states, path)
		}
	}
}

func loadChanged(set *collectionSet, states map[string]fileState, wanted map[string]specRef) {
	for path, ref := range wanted {
		data, err := readSpecFileBounded(path)
		if err != nil {
			if !states[path].readFailed {
				set.markRefreshError(ref, err)
			}
			states[path] = fileState{ref: ref, readFailed: true}
			continue
		}
		fingerprint := sha256.Sum256(data)
		if old, ok := states[path]; ok && !old.readFailed && old.fingerprint == fingerprint && old.ref == ref {
			continue
		}
		state := fileState{ref: ref, fingerprint: fingerprint}
		// Keep the previous page on a malformed partial write. Recording this
		// fingerprint avoids retrying an unchanged invalid file every poll.
		if err := set.add(ref, data); err != nil {
			set.markRefreshError(ref, err)
		}
		states[path] = state
	}
}

func readSpecFileBounded(path string) ([]byte, error) {
	const maxSpecFileBytes = 8 << 20
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("spec %s is not a regular file", path)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, maxSpecFileBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxSpecFileBytes {
		return nil, fmt.Errorf("spec %s exceeds %d bytes", path, maxSpecFileBytes)
	}
	return data, nil
}

func absolutePath(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		return path
	}
	return abs
}
