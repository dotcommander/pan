package review

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/dotcommander/pan/internal/analyze"
	"github.com/dotcommander/pan/internal/atomicfile"
)

const maxModelCacheBytes = 8 << 20

type modelScoreCache struct {
	sync.Mutex
	entries map[string]cachedModelScore
	dirty   map[string]cachedModelScore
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
	promptOrPolicy := o.Prompt
	if o.Jev {
		promptOrPolicy = "jev:" + verdictPolicyDigest(o.JevConfig)
	}
	data, _ := json.Marshal(struct {
		Contract, Model, BaseURL, Path, ContentHash, Lane, Prompt string
		Score                                                     int
		Why                                                       []string
	}{"pan.model-ranking/v2", o.Model, o.BaseURL, row.Path, contentHash, row.Lane, promptOrPolicy, row.Score, row.Why})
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
	score.CachedAt = time.Now().UnixNano()
	cache.Lock()
	defer cache.Unlock()
	if cache.entries == nil {
		cache.entries = map[string]cachedModelScore{}
	}
	if cache.dirty == nil {
		cache.dirty = map[string]cachedModelScore{}
	}
	cache.entries[key] = score
	cache.dirty[key] = score
	evictModelCache(cache.entries, modelCacheLimit)
}

func evictModelCache(entries map[string]cachedModelScore, limit int) {
	if limit <= 0 || len(entries) <= limit {
		return
	}
	type item struct {
		key      string
		cachedAt int64
	}
	ordered := make([]item, 0, len(entries))
	for k, v := range entries {
		ordered = append(ordered, item{key: k, cachedAt: v.CachedAt})
	}
	sort.Slice(ordered, func(i, j int) bool {
		if ordered[i].cachedAt != ordered[j].cachedAt {
			return ordered[i].cachedAt < ordered[j].cachedAt
		}
		return ordered[i].key < ordered[j].key
	})
	excess := len(entries) - limit
	for i := 0; i < excess; i++ {
		delete(entries, ordered[i].key)
	}
}

func cachePath(o ModelOptions) string { return filepath.Join(o.CacheDir, "verdicts-v2.json") }

func loadCacheEntries(path string) (map[string]cachedModelScore, error) {
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, maxModelCacheBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxModelCacheBytes {
		return nil, fmt.Errorf("model cache exceeds %d bytes", maxModelCacheBytes)
	}
	entries := map[string]cachedModelScore{}
	if err := json.Unmarshal(data, &entries); err != nil {
		return nil, err
	}
	return entries, nil
}

func readCacheEntries(path string) map[string]cachedModelScore {
	entries, _ := loadCacheEntries(path)
	return entries
}

func loadDiskCache(o ModelOptions, cache *modelScoreCache) {
	entries := readCacheEntries(cachePath(o))
	if entries == nil {
		return
	}
	evictModelCache(entries, modelCacheLimit)
	cache.Lock()
	defer cache.Unlock()
	for key, value := range entries {
		cache.entries[key] = value
	}
	evictModelCache(cache.entries, modelCacheLimit)
}

func persistDiskCache(o ModelOptions, cache *modelScoreCache) error {
	cache.Lock()
	if len(cache.dirty) == 0 {
		cache.Unlock()
		return nil
	}
	dirty := make(map[string]cachedModelScore, len(cache.dirty))
	for k, v := range cache.dirty {
		dirty[k] = v
	}
	cache.Unlock()

	if err := os.MkdirAll(o.CacheDir, 0o700); err != nil {
		return fmt.Errorf("create model cache dir: %w", err)
	}
	lockPath := filepath.Join(o.CacheDir, "verdicts-v2.lock")
	return withModelCacheLock(lockPath, func() error {
		merged, err := loadCacheEntries(cachePath(o))
		if err != nil {
			return fmt.Errorf("read model cache: %w", err)
		}
		if merged == nil {
			merged = make(map[string]cachedModelScore, len(dirty))
		}
		for k, v := range dirty {
			merged[k] = v
		}
		evictModelCache(merged, modelCacheLimit)
		data, err := json.Marshal(merged)
		if err != nil {
			return fmt.Errorf("encode model cache: %w", err)
		}
		if len(data) > maxModelCacheBytes {
			return fmt.Errorf("model cache exceeds %d bytes", maxModelCacheBytes)
		}
		if err := atomicfile.Write(cachePath(o), data, 0o600); err != nil {
			return fmt.Errorf("write model cache: %w", err)
		}
		return nil
	})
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
