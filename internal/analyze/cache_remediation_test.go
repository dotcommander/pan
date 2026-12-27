package analyze

import (
	"context"
	"encoding/json"
	"github.com/dotcommander/pan/internal/config"
	"os"
	"path/filepath"
	"testing"
)

func TestExplicitEmptyCaptureRoundTripAndMissingCaptureRejection(t *testing.T) {
	t.Parallel()
	root, dir := t.TempDir(), t.TempDir()
	cfg := config.Default()
	snap, err := Build(context.Background(), root, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := StoreCache(dir, root, cfg, snap, snap.Stamps()); err != nil {
		t.Fatal(err)
	}
	status := InspectCache(context.Background(), root, dir, cfg)
	if !status.Usable || status.Stale {
		t.Fatalf("empty inspection %#v", status)
	}
	loaded, status, err := LoadValidatedCache(context.Background(), root, dir, cfg)
	if err != nil || !status.Usable || loaded.Captured == nil || len(loaded.Files) != 0 {
		t.Fatalf("empty load %#v %#v %v", loaded, status, err)
	}
	snap.Captured = nil
	if _, err := StoreCache(t.TempDir(), root, cfg, snap, snap.Stamps()); err == nil {
		t.Fatal("missing capture must be distinct from explicit empty capture")
	}
}

func TestInspectAndLoadShareIdentityValidation(t *testing.T) {
	t.Parallel()
	for _, missing := range []bool{false, true} {
		t.Run(map[bool]string{false: "mismatch", true: "missing"}[missing], func(t *testing.T) {
			t.Parallel()
			root, dir := t.TempDir(), t.TempDir()
			cfg := config.Default()
			snap, err := Build(context.Background(), root, cfg)
			if err != nil {
				t.Fatal(err)
			}
			path, err := StoreCache(dir, root, cfg, snap, snap.Stamps())
			if err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			var entry CacheEntry
			if err := json.Unmarshal(data, &entry); err != nil {
				t.Fatal(err)
			}
			want := "snapshot_identity_mismatch"
			if missing {
				entry.Snapshot.Status.Snapshot = nil
				want = "snapshot_identity_missing"
			} else {
				entry.Snapshot.Status.Snapshot.ID = "invalid"
			}
			data, err = json.Marshal(entry)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, data, 0600); err != nil {
				t.Fatal(err)
			}
			inspected := InspectCache(context.Background(), root, dir, cfg)
			_, loaded, err := LoadValidatedCache(context.Background(), root, dir, cfg)
			if err == nil || inspected.Usable || loaded.Usable || inspected.Reason != want || loaded.Reason != want {
				t.Fatalf("inspection %#v load %#v error %v", inspected, loaded, err)
			}
		})
	}
}

func TestFingerprintIncludesNormalizedInstructionLimit(t *testing.T) {
	t.Parallel()
	cfg := config.Default()
	baseline := CacheFingerprint(cfg)
	cfg.MaxInstructions++
	if CacheFingerprint(cfg) == baseline {
		t.Fatal("instruction bound omitted")
	}
	cfg = config.Default()
	cfg.MaxInstructions = 0
	if CacheFingerprint(cfg) != baseline {
		t.Fatal("zero instruction bound should normalize")
	}
}

func TestClearPropagatesNonAbsenceErrors(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	// A nonempty directory occupying the owned file path makes Remove fail
	// without depending on elevated-user permission behavior.
	if err := os.Mkdir(filepath.Join(dir, CacheEntryFile), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, CacheEntryFile, "retained"), []byte("data"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := ClearCache(dir); err == nil {
		t.Fatal("remove failure discarded")
	}
	absent := t.TempDir()
	for i := 0; i < 2; i++ {
		if _, err := ClearCache(absent); err != nil {
			t.Fatal(err)
		}
	}
}
