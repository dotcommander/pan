package improve

import (
	"context"
	"fmt"
)

// ProposeDeadCodeContext derives detection and replacements from one capture.
func ProposeDeadCodeContext(ctx context.Context, root string, exclude []string) (*Proposal, error) {
	index, err := captureModule(ctx, root, exclude)
	if err != nil {
		return nil, err
	}
	return proposeCapturedDeadCode(ctx, index)
}

func proposeCapturedDeadCode(ctx context.Context, index *moduleIndex) (*Proposal, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	dead := index.deadSymbols()
	if len(dead) == 0 {
		return noDeadCodeProposal(index), nil
	}
	files, byFile := groupDeadSymbolsByFile(dead)
	changes, removed, err := removeDeadSymbols(ctx, index.snapshot, files, byFile)
	if err != nil {
		return nil, err
	}
	return &Proposal{
		Rationale:  fmt.Sprintf("remove %d unexported declaration(s) with zero module-wide references (deterministic lexical evidence)", len(removed)),
		Changes:    changes,
		Candidates: removed,
		Source:     ProposalSource,
	}, nil
}

// noDeadCodeProposal lists the same captured inventory used by detection.
func noDeadCodeProposal(index *moduleIndex) *Proposal {
	checked := make([]string, 0, min(len(index.files), 50))
	for _, file := range index.files {
		checked = append(checked, relSlash(index.snapshot.Root, file))
		if len(checked) == 50 {
			break
		}
	}
	limitations := []string{"lexical references only; semantic and runtime reachability not checked"}
	if len(index.files) > len(checked) {
		limitations = append(limitations, fmt.Sprintf("checked list truncated: %d of %d Go files shown", len(checked), len(index.files)))
	}
	return &Proposal{
		Rationale:   "no unexported declarations with zero references found; nothing to remove",
		Changes:     []FileChange{},
		Disposition: string(OutcomeNoCandidate),
		Checked:     checked,
		Limitations: limitations,
		Source:      ProposalSource,
	}
}
