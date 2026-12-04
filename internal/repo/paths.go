package repo

import (
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
)

// RelativePath resolves a lexical target under root. Absolute targets inside
// root and the root itself are accepted so callers can retain their own policy.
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

// JoinRelativeFile rejects absolute paths and root targets. Symlink and .git
// policies remain with the caller.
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

// RejectSymlinks checks an already contained relative path. Missing components
// are accepted for callers that create new files. includeLeaf selects whether a
// final symlink is an action target or a forbidden traversal.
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

// ReadFile opens a contained path through an OS-rooted handle and bounds its
// contents even if the file grows after the caller inspects its size.
func ReadFile(root, relative string, limit int64) ([]byte, error) {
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
