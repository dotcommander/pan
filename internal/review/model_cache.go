package review

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/dotcommander/pan/internal/analyze"
	"github.com/dotcommander/pan/internal/atomicfile"
)

type modelScoreCache struct {
	sync.Mutex
	entries map[string]cachedModelScore
}

func resolveModelCacheDir(o ModelOptions) (ModelOptions, error) {
	if o.CacheDir != "" {
		return o, nil
	}
	dir, err := os.UserCacheDir()
	if err != nil {
		return ModelOptions{}, fmt.Errorf("resolve model cache directory: %w", err)
	}
	o.CacheDir = filepath.Join(dir, "pan", "review")
	return o, nil
}

func cacheKey(o ModelOptions, row ReadItem) string {
	contentHash := o.ContentHashes[row.Path]
	data, _ := json.Marshal(struct {
		Contract, Model, BaseURL, Path, ContentHash, Lane, Prompt string
		Score                                                     int
		Why                                                       []string
	}{"pan.model-ranking/v2", o.Model, o.BaseURL, row.Path, contentHash, row.Lane, o.Prompt, row.Score, row.Why})
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func loadModelScore(o ModelOptions, cache *modelScoreCache, row ReadItem) (cachedModelScore, bool) {
	if o.NoCache || (o.ContentHashes != nil && o.ContentHashes[row.Path] == "") {
		return cachedModelScore{}, false
	}
	cache.Lock()
	defer cache.Unlock()
	score, ok := cache.entries[cacheKey(o, row)]
	return score, ok && score.Score >= minModelScore && score.Score <= maxModelScore
}
func storeModelScore(o ModelOptions, cache *modelScoreCache, key string, score cachedModelScore) {
	if o.NoCache {
		return
	}
	cache.Lock()
	defer cache.Unlock()
	if len(cache.entries) < modelCacheLimit {
		cache.entries[key] = score
	}
}
func cachePath(o ModelOptions) string { return filepath.Join(o.CacheDir, "verdicts-v2.json") }
func loadDiskCache(o ModelOptions, cache *modelScoreCache) {
	data, err := os.ReadFile(cachePath(o))
	if err != nil || len(data) > 8<<20 {
		return
	}
	entries := map[string]cachedModelScore{}
	if json.Unmarshal(data, &entries) != nil {
		return
	}
	cache.Lock()
	defer cache.Unlock()
	for key, value := range entries {
		if len(cache.entries) < modelCacheLimit {
			cache.entries[key] = value
		}
	}
}
func persistDiskCache(o ModelOptions, cache *modelScoreCache) {
	cache.Lock()
	data, err := json.Marshal(cache.entries)
	cache.Unlock()
	if err != nil || len(data) > 8<<20 {
		return
	}
	if os.MkdirAll(o.CacheDir, 0o700) != nil {
		return
	}
	_ = atomicfile.Write(cachePath(o), data, 0o600)
}

// CapturedContentHashes binds model cache reuse to the bytes admitted by the
// snapshot, independent of subsequent live-file changes.
func CapturedContentHashes(snap analyze.Snapshot) (map[string]string, error) {
	hashes := make(map[string]string, len(snap.Files))
	for _, file := range snap.Files {
		data, ok := snap.Source(file.Path)
		if !ok {
			return nil, fmt.Errorf("hash source capture missing: %s", file.Path)
		}
		sum := sha256.Sum256(data)
		hashes[file.Path] = hex.EncodeToString(sum[:])
	}
	return hashes, nil
}
