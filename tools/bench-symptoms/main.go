// Command bench-symptoms binds the verified frozen corpus to this checkout and
// runs Pan's context eval entry point with the embedded default configuration.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/dotcommander/pan/internal/analyze"
	"github.com/dotcommander/pan/internal/app"
	"github.com/dotcommander/pan/internal/cli"
	"github.com/dotcommander/pan/internal/config"
	"github.com/dotcommander/pan/internal/retrieval"
)

const fixture = "testdata/retrieval/pan-symptoms-v1"

func main() {
	if err := run(context.Background()); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	root := filepath.Join(fixture, "corpus")
	service := app.New(app.Deps{Config: config.Default(), SnapshotSource: "live"})
	snap, err := service.Snapshot(ctx, root)
	if err != nil {
		return err
	}
	if err := verifyCorpus(snap); err != nil {
		return err
	}
	cases, err := retrieval.LoadEvalCases(filepath.Join(fixture, "cases.jsonl"))
	if err != nil {
		return err
	}
	f, err := os.CreateTemp("", "pan-symptoms-*.jsonl")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = bindCases(json.NewEncoder(f), cases, snap.Status.Snapshot.ID)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	args := []string{"--repo", root, "--format", "json", "context", "eval", "--cases", f.Name()}
	return cli.Run(ctx, args, cli.Deps{App: service, Out: os.Stdout})
}

func verifyCorpus(snap analyze.Snapshot) error {
	data, err := os.ReadFile(filepath.Join(fixture, "manifest.json"))
	if err != nil {
		return err
	}
	var manifest struct {
		Revision string            `json:"revision"`
		SHA256   map[string]string `json:"sha256"`
	}
	if err := json.Unmarshal(data, &manifest); err != nil {
		return err
	}
	actual := analyze.ManifestFromSnapshot(snap)
	for path, want := range manifest.SHA256 {
		if got, ok := actual[path]; !ok || got != want {
			return fmt.Errorf("corpus %s: missing file or digest mismatch at %s", manifest.Revision, path)
		}
	}
	for path := range actual {
		if _, ok := manifest.SHA256[path]; !ok {
			return fmt.Errorf("corpus %s: unexpected file %s", manifest.Revision, path)
		}
	}
	return nil
}

func bindCases(enc *json.Encoder, cases []retrieval.EvalCase, snapshotID string) error {
	seen := make(map[string]bool)
	counts := make(map[string]int)
	for _, c := range cases {
		if seen[c.ID] || c.SnapshotID != "fixture:pan-symptoms-v1" || c.TokenBudget != 4096 || len(c.ExpectedAnchors) == 0 {
			return fmt.Errorf("invalid symptom fixture case %s", c.ID)
		}
		seen[c.ID] = true
		counts[c.Classification]++
		c.SnapshotID = snapshotID
		if err := enc.Encode(c); err != nil {
			return err
		}
	}
	if counts["nonlexical"] != 8 || counts["lexical"] != 4 {
		return fmt.Errorf("expected eight symptoms and four controls, got %v", counts)
	}
	return nil
}
