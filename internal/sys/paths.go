package sys

import (
	"fmt"
	"io"
	"math"
	"os"
	"path"
	"path/filepath"
	"strings"

	"golang.org/x/mod/modfile"
)

// --- Glob matching (formerly internal/pathmatch) ---

// MatchGlob reports whether value matches pattern using doublestar semantics.
func MatchGlob(pattern, value string) bool {
	return matchSegments(strings.Split(pattern, "/"), strings.Split(value, "/"))
}

// MatchAnyGlob reports whether value matches at least one pattern.
func MatchAnyGlob(patterns []string, value string) bool {
	for _, pattern := range patterns {
		if MatchGlob(pattern, value) {
			return true
		}
	}
	return false
}

// ValidateGlob rejects empty/blank patterns and invalid path.Match syntax.
func ValidateGlob(pattern string) error {
	if strings.TrimSpace(pattern) == "" {
		return fmt.Errorf("empty glob pattern")
	}
	for _, segment := range strings.Split(pattern, "/") {
		if _, err := path.Match(segment, ""); err != nil {
			return fmt.Errorf("invalid glob pattern %q: %w", pattern, err)
		}
	}
	return nil
}

func matchSegments(pattern, value []string) bool {
	collapsed := make([]string, 0, len(pattern))
	for _, seg := range pattern {
		if seg == "**" && len(collapsed) > 0 && collapsed[len(collapsed)-1] == "**" {
			continue
		}
		collapsed = append(collapsed, seg)
	}
	n := len(value)
	prev := make([]bool, n+1)
	curr := make([]bool, n+1)
	prev[0] = true
	for _, seg := range collapsed {
		clear(curr)
		if seg == "**" {
			curr[0] = prev[0]
			for j := 1; j <= n; j++ {
				curr[j] = prev[j] || curr[j-1]
			}
		} else {
			for j := 1; j <= n; j++ {
				if prev[j-1] {
					if matched, err := path.Match(seg, value[j-1]); err == nil && matched {
						curr[j] = true
					}
				}
			}
		}
		prev, curr = curr, prev
	}
	return prev[n]
}

// --- Contained repository paths (formerly internal/repo/paths.go) ---

// RelativePath resolves a lexical target under root.
func RelativePath(root, target string) (string, error) {
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(rootAbs, filepath.FromSlash(target))
	}
	relative, err := filepath.Rel(rootAbs, target)
	if err != nil {
		return "", err
	}
	if relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) || filepath.IsAbs(relative) {
		return "", fmt.Errorf("path %q escapes repository root", target)
	}
	return filepath.ToSlash(relative), nil
}

// JoinRelativeFile rejects absolute paths and root targets.
func JoinRelativeFile(root, relative string) (string, string, error) {
	if filepath.IsAbs(relative) {
		return "", "", fmt.Errorf("absolute path %q not allowed", relative)
	}
	rel, err := RelativePath(root, relative)
	if err != nil {
		return "", "", err
	}
	if rel == "." {
		return "", "", fmt.Errorf("path %q targets repository root", relative)
	}
	return filepath.Join(root, filepath.FromSlash(rel)), rel, nil
}

// RejectSymlinks checks an already contained relative path for symlink hops.
func RejectSymlinks(root, relative string, includeLeaf bool) error {
	_, rel, err := JoinRelativeFile(root, relative)
	if err != nil {
		return err
	}
	parts := strings.Split(rel, "/")
	if !includeLeaf {
		parts = parts[:len(parts)-1]
	}
	current := root
	for _, part := range parts {
		current = filepath.Join(current, part)
		info, err := os.Lstat(current)
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("inspect path %q: %w", relative, err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("path %q traverses symlink %q", relative, current)
		}
	}
	return nil
}

// ReadRootFile opens a contained path through os.OpenRoot and bounds its size.
func ReadRootFile(root, relative string, limit int64) ([]byte, error) {
	if limit < 0 {
		return nil, fmt.Errorf("negative read limit: %d", limit)
	}
	_, rel, err := JoinRelativeFile(root, relative)
	if err != nil {
		return nil, err
	}
	handle, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer handle.Close()
	file, err := handle.Open(filepath.FromSlash(rel))
	if err != nil {
		return nil, err
	}
	defer file.Close()
	readLimit := limit
	if limit < math.MaxInt64 {
		readLimit++
	}
	data, err := io.ReadAll(io.LimitReader(file, readLimit))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("file %q exceeds %d bytes", relative, limit)
	}
	return data, nil
}

// --- Go module identity (formerly internal/repo/module.go) ---

const maxGoModBytes = 1 << 20

// ModulePath reads the Go module identity at root.
func ModulePath(root string) string {
	data, err := ReadRootFile(root, "go.mod", maxGoModBytes)
	if err != nil {
		return ""
	}
	return ModulePathBytes(data)
}

// ModulePathBytes reads the module directive from a captured go.mod.
func ModulePathBytes(data []byte) string { return modfile.ModulePath(data) }
