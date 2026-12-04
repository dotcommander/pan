package improve

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/dotcommander/pan/internal/analyze"
	"github.com/dotcommander/pan/internal/cache"
	"github.com/dotcommander/pan/internal/config"
	"github.com/dotcommander/pan/internal/ranking"
	"github.com/dotcommander/pan/internal/refevidence"
	"github.com/dotcommander/pan/internal/repo"
	"github.com/dotcommander/pan/internal/review"
	"github.com/dotcommander/pan/internal/scan"
)

func TestCandidateEvidenceUsesCapturedBytes(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeFile(t, root, "go.mod", fixtureGoMod)
	writeFile(t, root, "a.go", "package sample\n// helper helper\nfunc helper() {}\n")
	snap, err := analyze.Build(t.Context(), root, config.Default())
	if err != nil {
		t.Fatal(err)
	}
	corpus, err := refevidence.NewGo(t.Context(), snap)
	if err != nil {
		t.Fatal(err)
	}
	want, err := candidateSymbols(t.Context(), snap, corpus)
	if err != nil {
		t.Fatal(err)
	}
	if len(want) != 1 || want[0].refs != 2 || want[0].snippet != "func helper() {}" {
		t.Fatalf("captured candidates = %#v", want)
	}
	if err := os.WriteFile(filepath.Join(root, "a.go"), []byte("replaced"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(root, "go.mod")); err != nil {
		t.Fatal(err)
	}
	corpus, err = refevidence.NewGo(t.Context(), snap)
	if err != nil {
		t.Fatal(err)
	}
	got, err := candidateSymbols(t.Context(), snap, corpus)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("candidates changed after live source replacement: %#v", got)
	}
	snap.Files = nil
	corpus, err = refevidence.NewGo(t.Context(), snap)
	if err != nil {
		t.Fatal(err)
	}
	got, err = candidateSymbols(t.Context(), snap, corpus)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("filtered captured candidate leaked: %#v", got)
	}
}

func TestCapturedConsumerParityFreshAndValidatedCache(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeFile(t, root, "go.mod", "module example.com/captured\n")
	writeFile(t, root, "a.go", "package sample\nimport \"os\"\n// helper helper\nfunc helper() { os.Getenv(\"CAPTURED\"); panic(\"captured\") }\n")
	writeFile(t, root, "a_test.go", "package sample\nfunc testUse() { helper() }\n")
	writeFile(t, root, "empty.txt", "")
	cfg := config.Default()
	fresh, err := analyze.Build(t.Context(), root, cfg)
	if err != nil {
		t.Fatal(err)
	}
	cacheDir := t.TempDir()
	if _, err := cache.Store(cacheDir, root, cfg, fresh, fresh.Stamps()); err != nil {
		t.Fatal(err)
	}
	cached, status, err := cache.LoadValidated(t.Context(), root, cacheDir, cfg)
	if err != nil || !status.Usable {
		t.Fatalf("load validated cache = %#v, %v", status, err)
	}
	type evidence struct {
		reports    scan.ReviewSourceReports
		candidates []packetCandidate
		ranks      []ranking.RankedFile
		paths      []string
		hashes     map[string]string
	}
	collect := func(snap analyze.Snapshot) evidence {
		t.Helper()
		index, err := refevidence.NewGo(t.Context(), snap)
		if err != nil {
			t.Fatal(err)
		}
		candidates, err := candidateSymbols(t.Context(), snap, index)
		if err != nil {
			t.Fatal(err)
		}
		reports, err := scan.ReviewSources(t.Context(), snap, scan.ReviewSourceOptions{})
		if err != nil {
			t.Fatal(err)
		}
		paths, err := review.ReportPaths(snap)
		if err != nil {
			t.Fatal(err)
		}
		hashes, err := review.CapturedContentHashes(snap)
		if err != nil {
			t.Fatal(err)
		}
		return evidence{reports: reports, candidates: candidates, ranks: ranking.Rank(snap, repo.ModulePathBytes(snap.Captured["go.mod"]), ranking.Options{Intent: "captured helper"}), paths: paths, hashes: hashes}
	}
	want := collect(fresh)
	if len(want.candidates) != 1 || want.candidates[0].snippet != "func helper() { os.Getenv(\"CAPTURED\"); panic(\"captured\") }" {
		t.Fatalf("candidate baseline = %#v", want.candidates)
	}
	if got := collect(cached); !reflect.DeepEqual(got, want) {
		t.Fatalf("validated cache consumers differ\n got %#v\nwant %#v", got, want)
	}
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/replaced\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(root, "a.go")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "a.go"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "a_test.go"), []byte("package changed\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(root, "empty.txt")); err != nil {
		t.Fatal(err)
	}
	for name, snap := range map[string]analyze.Snapshot{"fresh": fresh, "validated_cache": cached} {
		if got := collect(snap); !reflect.DeepEqual(got, want) {
			t.Fatalf("%s consumers changed after live edits\n got %#v\nwant %#v", name, got, want)
		}
	}
}
