package improve

import (
	"errors"
	"fmt"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// ValidateTestChanges applies containment checks requiring every generated
// change to be a new, non-empty Go test file outside denied paths.
func ValidateTestChanges(root string, changes []FileChange) error {
	return ValidateTestChangesInRepo(root, nil, nil, changes)
}

// ValidateTestChangesInRepo validates generated tests against root containment,
// exclusions, denied secret paths, duplicates, and protected existing tests.
func ValidateTestChangesInRepo(root string, exclude []string, existing map[string]bool, changes []FileChange) error {
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return fmt.Errorf("resolve root: %w", err)
	}
	if len(changes) == 0 {
		return errors.New("empty test generation")
	}
	excludeSet := make(map[string]bool, len(exclude))
	for _, entry := range exclude {
		cleaned := strings.TrimSuffix(filepath.ToSlash(filepath.Clean(entry)), "/")
		if cleaned != "" && cleaned != "." {
			excludeSet[cleaned] = true
		}
	}
	seen := make(map[string]bool, len(changes))
	for _, change := range changes {
		if err := validateTestChange(rootAbs, excludeSet, existing, seen, change); err != nil {
			return err
		}
	}
	return nil
}

func validateTestChange(rootAbs string, excludeSet, existing, seen map[string]bool, change FileChange) error {
	if strings.TrimSpace(change.FilePath) == "" {
		return fmt.Errorf("invalid test file path %q", change.FilePath)
	}
	full, err := SafeProposalPath(rootAbs, change.FilePath)
	if err != nil {
		return err
	}
	rel, err := filepath.Rel(rootAbs, full)
	if err != nil {
		return fmt.Errorf("resolve test path %q: %w", change.FilePath, err)
	}
	slash := filepath.ToSlash(rel)
	if !strings.HasSuffix(slash, "_test.go") {
		return fmt.Errorf("test generation path %q is not a contained _test.go file", change.FilePath)
	}
	if deniedProviderPath(slash) || isExcludedPath(slash, excludeSet) {
		return fmt.Errorf("excluded test path %q", change.FilePath)
	}
	if seen[slash] {
		return fmt.Errorf("duplicate test path %q", change.FilePath)
	}
	seen[slash] = true
	if existing != nil {
		if existing[slash] {
			return fmt.Errorf("existing test file %q cannot be overwritten", change.FilePath)
		}
	} else if _, statErr := os.Lstat(full); statErr == nil {
		return fmt.Errorf("existing test file %q cannot be overwritten", change.FilePath)
	}
	if strings.TrimSpace(change.NewContents) == "" {
		return fmt.Errorf("test generation may not delete %q", change.FilePath)
	}
	if _, err := parser.ParseFile(token.NewFileSet(), full, change.NewContents, parser.AllErrors); err != nil {
		return fmt.Errorf("parse generated test %q: %w", change.FilePath, err)
	}
	return nil
}

func collectExistingTestFiles(root string) map[string]bool {
	found := make(map[string]bool)
	_ = filepath.WalkDir(root, func(current string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if entry.IsDir() {
			if entry.Name() == gitDirName {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(entry.Name(), "_test.go") {
			return nil
		}
		if rel, err := filepath.Rel(root, current); err == nil {
			found[filepath.ToSlash(rel)] = true
		}
		return nil
	})
	return found
}

func prepIdentityReason(baseline, post TestResult, batched bool) string {
	if !batched {
		return testIdentityReason(baseline, post)
	}
	pkgs := make(map[string]bool)
	for _, id := range post.Tests {
		if pkg, _, ok := cutTab(id); ok && pkg != "" {
			pkgs[pkg] = true
		}
	}
	for _, id := range post.Skipped {
		if pkg, _, ok := cutTab(id); ok && pkg != "" {
			pkgs[pkg] = true
		}
	}
	if len(pkgs) == 0 {
		return ""
	}
	filtered := TestResult{
		Tests:   filterTestsByPackage(baseline.Tests, pkgs),
		Skipped: filterTestsByPackage(baseline.Skipped, pkgs),
	}
	return testIdentityReason(filtered, post)
}

func filterTestsByPackage(ids []string, pkgs map[string]bool) []string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if pkg, _, ok := cutTab(id); ok && pkgs[pkg] {
			out = append(out, id)
		}
	}
	return out
}
