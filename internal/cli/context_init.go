package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/dotcommander/pan/internal/atomicfile"
)

const (
	contextHookMarker = "# pan post-commit hook"
	contextHookScript = "#!/bin/sh\n" + contextHookMarker + "\ncommand -v pan >/dev/null 2>&1 && pan cache warm >/dev/null 2>&1 || true\n"
)

// ContextInitResult describes repository-local compatibility scaffolding.
type ContextInitResult struct {
	Directory string   `json:"directory"`
	Written   []string `json:"written,omitempty"`
	Skipped   []string `json:"skipped,omitempty"`
}

func runContextInit(directory string, force, noHook, noConfig bool) (ContextInitResult, error) {
	root, err := filepath.Abs(directory)
	if err != nil {
		return ContextInitResult{}, fmt.Errorf("resolve repository directory: %w", err)
	}
	result := ContextInitResult{Directory: root}
	_ = noConfig
	if noHook {
		return result, nil
	}
	if err := writeContextHook(root, force, &result); err != nil {
		return result, err
	}
	return result, nil
}

func writeContextHook(root string, force bool, result *ContextInitResult) error {
	gitDir := filepath.Join(root, ".git")
	gitInfo, err := os.Lstat(gitDir)
	if os.IsNotExist(err) {
		result.Skipped = append(result.Skipped, "post-commit (not a git repository)")
		return nil
	}
	if err != nil {
		return fmt.Errorf("inspect git directory: %w", err)
	}
	if !gitInfo.IsDir() || gitInfo.Mode()&os.ModeSymlink != 0 {
		result.Skipped = append(result.Skipped, "post-commit (.git is not a directory)")
		return nil
	}
	hooks := filepath.Join(gitDir, "hooks")
	if hooksInfo, hooksErr := os.Lstat(hooks); hooksErr == nil {
		if !hooksInfo.IsDir() || hooksInfo.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("refusing to write post-commit hook: %s is not a real directory", hooks)
		}
	} else if !os.IsNotExist(hooksErr) {
		return fmt.Errorf("inspect git hooks directory: %w", hooksErr)
	}
	if err := os.MkdirAll(hooks, 0o750); err != nil {
		return fmt.Errorf("create git hooks directory: %w", err)
	}
	hook := filepath.Join(hooks, "post-commit")
	current, err := os.ReadFile(hook)
	if err == nil && !strings.Contains(string(current), contextHookMarker) && !force {
		return fmt.Errorf("refusing to replace existing post-commit hook %s; use --force", hook)
	}
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("read post-commit hook: %w", err)
	}
	if err := atomicfile.WriteWithOptions(hook, []byte(contextHookScript), 0o755, atomicfile.Options{ExactMode: true}); err != nil {
		return fmt.Errorf("write post-commit hook: %w", err)
	}
	result.Written = append(result.Written, hook)
	return nil
}
