package clean

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/dotcommander/pan/internal/repo"
)

const maxIgnoreFileBytes = 1 << 20

// loadIgnorePatterns reads the clean ignore file (default .pancleanignore)
// from the scan root. Format: one pattern per
// line; # comments and blank lines are skipped. Missing files mean no
// suppression; read, containment, or parse errors fail closed.
func loadIgnorePatterns(root, name string) ([]string, error) {
	if name == "" {
		return nil, nil
	}
	data, err := repo.ReadFile(root, name, maxIgnoreFileBytes)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read ignore file %q: %w", name, err)
	}

	var patterns []string
	scanner := bufio.NewScanner(bytes.NewReader(data))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		patterns = append(patterns, line)
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("parse ignore file %q: %w", name, err)
	}
	return patterns, nil
}

// markSuppressed flags files matching ignore-file patterns.
func markSuppressed(files []FileInfo, patterns []string) {
	if len(patterns) == 0 {
		return
	}
	for i := range files {
		for _, pattern := range patterns {
			if matchesIgnorePattern(pattern, files[i].RelPath) {
				files[i].Suppressed = true
				break
			}
		}
	}
}

func matchesIgnorePattern(pattern, relPath string) bool {
	dirPattern := strings.HasSuffix(pattern, "/")
	pattern = filepath.Clean(pattern)
	relPath = filepath.Clean(relPath)
	if dirPattern {
		prefix := strings.TrimSuffix(pattern, string(os.PathSeparator))
		return relPath == prefix || strings.HasPrefix(relPath, prefix+string(os.PathSeparator))
	}
	if matched, err := filepath.Match(pattern, relPath); err == nil && matched {
		return true
	}
	matched, err := filepath.Match(pattern, filepath.Base(relPath))
	return err == nil && matched
}
