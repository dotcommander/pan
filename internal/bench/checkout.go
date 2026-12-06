package bench

// This file owns per-instance checkouts: work-directory lifecycle and the
// read-only `git archive` extraction with tar-safety guards.

import (
	"archive/tar"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/dotcommander/pan/internal/gitexec"
	"github.com/dotcommander/pan/internal/ownedprocess"
)

// resetWorkDir removes one work directory and recreates it empty. The
// directory must sit directly under workRoot so removal stays contained.
func resetWorkDir(workRoot, workDir string) error {
	if workRoot == "" || workDir == "" || workDir == "/" || workDir == "." || workDir == ".." {
		return errors.New("work directory is required")
	}
	absRoot, err := filepath.Abs(workRoot)
	if err != nil {
		return fmt.Errorf("resolve work root: %w", err)
	}
	absDir, err := filepath.Abs(workDir)
	if err != nil {
		return fmt.Errorf("resolve work directory: %w", err)
	}
	rel, err := filepath.Rel(absRoot, absDir)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || strings.ContainsRune(rel, filepath.Separator) {
		return fmt.Errorf("work directory %q escapes work root %q", workDir, workRoot)
	}
	if err := os.MkdirAll(absRoot, 0o755); err != nil {
		return fmt.Errorf("prepare work root: %w", err)
	}
	if err := os.RemoveAll(absDir); err != nil {
		return fmt.Errorf("reset work directory: %w", err)
	}
	return os.Mkdir(absDir, 0o755)
}

// extractArchive streams `git archive --format=tar <commit>` from the mirror
// into dst, extracting regular files and directories only. It reports
// whether the extraction was started (a started-but-failed extraction leaves
// partial content the caller should treat as a checkout failure, not an
// environment error) and any error. The mirror itself is only read.
func extractArchive(ctx context.Context, mirror, commit, dst string) (bool, error) {
	if strings.HasPrefix(commit, "-") || strings.ContainsFunc(commit, func(r rune) bool { return r <= 0x20 || r == 0x7f }) {
		return false, fmt.Errorf("invalid commit %q", commit)
	}
	if _, err := exec.LookPath("git"); err != nil {
		return false, errors.New("git is not installed")
	}
	cmd := gitexec.Command(mirror, "archive", "--format=tar", "--end-of-options", commit)
	started := false
	_, err := gitexec.Read(ctx, cmd, ownedprocess.Limits{StdoutBytes: int(maxArchiveBytes), StderrBytes: 4096}, func(stdout io.Reader) error {
		started = true
		reader := tar.NewReader(stdout)
		files := 0
		for {
			header, err := reader.Next()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				return fmt.Errorf("read archive: %w", err)
			}
			target, safe := archiveTarget(dst, header.Name)
			if !safe {
				return fmt.Errorf("archive entry %q escapes work directory", header.Name)
			}
			switch header.Typeflag {
			case tar.TypeDir:
				if err := os.MkdirAll(target, 0o755); err != nil {
					return err
				}
			case tar.TypeReg:
				if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
					return err
				}
				if err := writeBounded(target, reader, header.Size); err != nil {
					return err
				}
				files++
			}
		}
		// Read trailing archive padding so Git's exit status is authoritative.
		if _, err := io.Copy(io.Discard, stdout); err != nil {
			return err
		}
		if files == 0 {
			return errors.New("archive is empty")
		}
		return nil
	})
	return started, err
}

// archiveTarget resolves one archive entry name under dst, rejecting
// absolute paths and any escape outside dst.
func archiveTarget(dst, name string) (string, bool) {
	name = filepath.ToSlash(name)
	if name == "" || strings.HasPrefix(name, "/") {
		return "", false
	}
	clean := filepath.Clean(name)
	if clean == ".." || strings.HasPrefix(clean, "../") {
		return "", false
	}
	return filepath.Join(dst, filepath.FromSlash(clean)), true
}

// writeBounded writes one extracted file, enforcing the header's declared
// size against the actual stream.
func writeBounded(target string, reader io.Reader, declared int64) error {
	file, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	written, copyErr := io.Copy(file, io.LimitReader(reader, declared+1))
	closeErr := file.Close()
	if copyErr != nil {
		return copyErr
	}
	if closeErr != nil {
		return closeErr
	}
	if written != declared {
		return fmt.Errorf("file %s: expected %d bytes, wrote %d", target, declared, written)
	}
	return nil
}
