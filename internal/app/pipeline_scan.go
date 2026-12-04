package app

import (
	"context"
	"fmt"

	"gopkg.in/yaml.v3"

	"github.com/dotcommander/pan/internal/pipeline/scan"
	"github.com/dotcommander/pan/internal/pipeline/spec"
	"github.com/dotcommander/pan/internal/ranking"
)

// PipelineScanResult is the serialised pipeline spec and the repository root
// used to produce it. UpdatePath is non-empty when --update supplied a spec.
type PipelineScanResult struct {
	Data        []byte
	Root        string
	UpdatePath  string
	ProjectName string `json:"-"`
}

// PipelineScan scans root into a pipeline spec. When update is supplied, its
// human-authored fields are merged into the fresh scan before serialisation.
func (s Service) PipelineScan(ctx context.Context, root string, maxPhases, maxStages int, update string) (PipelineScanResult, error) {
	index := ranking.NewGo(root, ranking.GoConfig{})
	scanned, err := scan.ScanIndex(ctx, index, scan.Config{MaxPhases: maxPhases, MaxStages: maxStages})
	if err != nil {
		return PipelineScanResult{}, err
	}
	source := index.Source()
	result := PipelineScanResult{Root: source.Root, ProjectName: spec.ProjectNameFrom(source.Root, source.ReadFile)}
	if update != "" {
		result.UpdatePath, err = spec.Resolve(update)
		if err != nil {
			return PipelineScanResult{}, fmt.Errorf("resolve --update: %w", err)
		}
		existing, loadErr := spec.Load(result.UpdatePath)
		if loadErr != nil {
			return PipelineScanResult{}, fmt.Errorf("load existing spec: %w", loadErr)
		}
		scanned = scan.Merge(existing, scanned)
	}
	// Merge deliberately omits Root, so set it after all merge work.
	scanned.Root = result.Root
	result.Data, err = yaml.Marshal(scanned)
	if err != nil {
		return PipelineScanResult{}, fmt.Errorf("marshal: %w", err)
	}
	return result, nil
}
