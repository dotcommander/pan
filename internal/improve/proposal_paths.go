package improve

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/dotcommander/pan/internal/repo"
)

// SafeProposalPath resolves a proposal path inside root and rejects absolute,
// escaping, and symlink-traversing paths. ApplyProposal uses it too because
// prep proposals may intentionally write test files that ValidateProposal
// correctly forbids for refactors.
func SafeProposalPath(root, filePath string) (string, error) {
	if strings.TrimSpace(filePath) == "" {
		return "", errors.New("empty file path in proposal")
	}
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return "", fmt.Errorf("resolve root: %w", err)
	}
	full, rel, err := repo.JoinRelativeFile(rootAbs, filePath)
	if err != nil {
		return "", err
	}
	for _, part := range strings.Split(filepath.ToSlash(rel), "/") {
		if part == gitDirName {
			return "", fmt.Errorf("path %q enters .git", filePath)
		}
	}
	if err := rejectProposalSymlinks(rootAbs, rel, filePath); err != nil {
		return "", err
	}
	return full, nil
}

func rejectProposalSymlinks(root, rel, original string) error {
	if err := repo.RejectSymlinks(root, rel, true); err != nil {
		return fmt.Errorf("inspect proposal path %q: %w", original, err)
	}
	return nil
}
