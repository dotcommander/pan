package clean

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/dotcommander/pan/internal/atomicfile"
)

// backupPrefix names pre-apply backups inside the archive directory.
const backupPrefix = "pre-cleanup-"

// CollectTargets returns the slash-relative paths an action list would
// touch: removal targets plus move sources and destinations. Git-only
// actions operate on tracked files that also appear as move/remove targets
// or exist on disk, so their paths are included too.
func CollectTargets(actions []Action) []string {
	var paths []string
	seen := map[string]bool{}
	add := func(p string) {
		if p == "" || seen[p] {
			return
		}
		seen[p] = true
		paths = append(paths, p)
	}
	for _, a := range actions {
		if a.Comment {
			continue
		}
		add(a.Source)
		add(a.Target)
	}
	return paths
}

// CreateBackup writes a tar.gz of every existing target under the archive
// directory and returns its slash-relative path plus the number of archived
// paths. When no target exists it returns ("", 0, nil). Directory targets
// are archived recursively; symlinks are stored with their link targets;
// every archived path must stay inside the scan root.
func CreateBackup(root, archiveDir string, targets []string, now time.Time) (string, int, error) {
	existing, err := existingTargets(root, targets)
	if err != nil {
		return "", 0, err
	}
	if len(existing) == 0 {
		return "", 0, nil
	}

	absArchive, err := prepareArchiveDir(root, archiveDir)
	if err != nil {
		return "", 0, err
	}
	ts := now.Format("20060102-150405")
	tarPath, err := uniquePath(filepath.Join(absArchive, backupPrefix+ts+".tar.gz"))
	if err != nil {
		return "", 0, err
	}
	relPath, err := writeBackupArchive(root, tarPath, existing)
	if err != nil {
		if relPath == "" {
			return "", 0, err
		}
		return relPath, len(existing), err
	}
	return relPath, len(existing), nil
}

// existingTargets filters the touch list down to paths that exist on disk,
// validating every path against the scan root first.
func existingTargets(root string, targets []string) ([]string, error) {
	var existing []string
	for _, target := range targets {
		abs, err := safeJoin(root, target)
		if err != nil {
			return nil, fmt.Errorf("backup target: %w", err)
		}
		if _, statErr := os.Lstat(abs); statErr == nil {
			existing = append(existing, target)
		} else if !os.IsNotExist(statErr) {
			return nil, fmt.Errorf("inspect backup target %q: %w", target, statErr)
		}
	}
	return existing, nil
}

// prepareArchiveDir resolves and creates the archive directory, refusing a
// symlinked archive directory so a backup can never escape the root.
func prepareArchiveDir(root, archiveDir string) (string, error) {
	absArchive, err := safeJoin(root, archiveDir)
	if err != nil {
		return "", fmt.Errorf("backup directory: %w", err)
	}
	rootFS, rootErr := os.OpenRoot(root)
	if rootErr != nil {
		return "", fmt.Errorf("open scan root: %w", rootErr)
	}
	defer func() { _ = rootFS.Close() }()

	rel := filepath.FromSlash(slashClean(archiveDir))
	info, statErr := rootFS.Lstat(rel)
	if statErr == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("backup directory %q is a symlink", archiveDir)
		}
	} else if !os.IsNotExist(statErr) {
		return "", fmt.Errorf("inspect backup directory: %w", statErr)
	}
	if mkErr := rootFS.MkdirAll(rel, dirPerm); mkErr != nil {
		return "", fmt.Errorf("create backup directory: %w", mkErr)
	}
	return absArchive, nil
}

// writeBackupArchive streams every existing target into one tar.gz at
// tarPath and returns its root-relative slash path.
func writeBackupArchive(root, tarPath string, existing []string) (string, error) {
	rootFS, rootErr := os.OpenRoot(root)
	if rootErr != nil {
		return "", fmt.Errorf("open scan root: %w", rootErr)
	}
	defer func() { _ = rootFS.Close() }()

	err := atomicfile.StreamNew(tarPath, filePerm, func(out io.Writer) error {
		return writeArchivePayload(rootFS, root, existing, out, defaultArchiveLayers)
	})
	var published *atomicfile.PublishedError
	if err != nil && !errors.As(err, &published) {
		return "", err
	}
	rel, relErr := filepath.Rel(root, tarPath)
	if relErr != nil {
		return "", fmt.Errorf("resolve backup path: %w", relErr)
	}
	return filepath.ToSlash(rel), err
}

// backupWriter bundles the archive writer with the root-scoped
// filesystem and scan root so the per-entry helpers stay within the
// argument limit.
type backupWriter struct {
	tw     tarSink
	rootFS *os.Root
	root   string
}

// addPath archives one target path, recursing into directories inside rootFS
// without following symlinks.
func (w backupWriter) addPath(name string) error {
	if _, err := safeJoin(w.root, name); err != nil {
		return fmt.Errorf("backup target: %w", err)
	}
	return w.walkEntry(name, filepath.FromSlash(slashClean(name)))
}

func (w backupWriter) walkEntry(name, nativeRel string) error {
	info, statErr := w.rootFS.Lstat(nativeRel)
	if statErr != nil {
		return fmt.Errorf("read backup path %s: %w", name, statErr)
	}
	if err := w.writeEntry(nativeRel, info); err != nil {
		return err
	}
	if !info.IsDir() {
		return nil
	}
	dir, openErr := w.rootFS.Open(nativeRel)
	if openErr != nil {
		return fmt.Errorf("read backup path %s: %w", name, openErr)
	}
	names, readErr := dir.Readdirnames(-1)
	closeErr := dir.Close()
	if err := errors.Join(readErr, closeErr); err != nil {
		return fmt.Errorf("read backup path %s: %w", name, err)
	}
	sort.Strings(names)
	for _, child := range names {
		if err := w.walkEntry(name, filepath.Join(nativeRel, child)); err != nil {
			return err
		}
	}
	return nil
}

// writeEntry stores one walked path in the archive. Regular files and symlinks
// are read through the root-scoped filesystem so a raced or symlinked
// path can never pull outside-root content into the backup.
func (w backupWriter) writeEntry(rel string, info os.FileInfo) error {
	slash := filepath.ToSlash(rel)
	header, headerErr := tar.FileInfoHeader(info, "")
	if headerErr != nil {
		return fmt.Errorf("archive %s: %w", slash, headerErr)
	}
	header.Name = slash
	if info.Mode()&os.ModeSymlink != 0 {
		link, linkErr := w.rootFS.Readlink(rel)
		if linkErr != nil {
			return fmt.Errorf("read backup symlink %s: %w", slash, linkErr)
		}
		header.Linkname = link
	}
	if writeErr := w.tw.WriteHeader(header); writeErr != nil {
		return fmt.Errorf("write backup header %s: %w", slash, writeErr)
	}
	if !info.Mode().IsRegular() {
		return nil
	}
	return w.copyFile(rel, slash)
}

// copyFile streams one regular file into the archive.
func (w backupWriter) copyFile(rel, display string) error {
	f, openErr := w.rootFS.Open(rel)
	if openErr != nil {
		return fmt.Errorf("open backup file %s: %w", display, openErr)
	}
	_, copyErr := io.Copy(w.tw, f)
	closeErr := f.Close()
	if copyErr != nil {
		return fmt.Errorf("copy backup file %s: %w", display, copyErr)
	}
	if closeErr != nil {
		return fmt.Errorf("close backup file %s: %w", display, closeErr)
	}
	return nil
}

// uniquePath returns path when free, otherwise inserts -1, -2, ... before
// the extension until a free name is found. Compound archive/manifest suffixes
// (.tar.gz, .manifest.json) are preserved as a single extension.
func uniquePath(p string) (string, error) {
	return uniquePathWithStat(p, os.Lstat)
}

func uniquePathInRoot(rootFS *os.Root, rel string) (string, error) {
	return uniquePathWithStat(rel, rootFS.Lstat)
}

func uniquePathWithStat(p string, lstat func(string) (os.FileInfo, error)) (string, error) {
	if _, err := lstat(p); err != nil {
		if os.IsNotExist(err) {
			return p, nil
		}
		return "", fmt.Errorf("inspect path %q: %w", p, err)
	}
	stem, ext := splitCompoundExt(p)
	for i := 1; i < 1000; i++ {
		candidate := fmt.Sprintf("%s-%d%s", stem, i, ext)
		if _, err := lstat(candidate); err != nil {
			if os.IsNotExist(err) {
				return candidate, nil
			}
			return "", fmt.Errorf("inspect path %q: %w", candidate, err)
		}
	}
	return "", fmt.Errorf("exhausted unique path slots for %q", p)
}

func splitCompoundExt(p string) (stem, ext string) {
	for _, compound := range []string{".tar.gz", ".manifest.json"} {
		if strings.HasSuffix(p, compound) {
			return strings.TrimSuffix(p, compound), compound
		}
	}
	ext = filepath.Ext(p)
	return strings.TrimSuffix(p, ext), ext
}

// Archive seams are per call so failure fixtures do not mutate shared state.
type tarSink interface {
	io.Writer
	WriteHeader(*tar.Header) error
	Close() error
}
type archiveLayers func(io.Writer) (tarSink, io.WriteCloser)

func defaultArchiveLayers(out io.Writer) (tarSink, io.WriteCloser) {
	gz := gzip.NewWriter(out)
	return tar.NewWriter(gz), gz
}
func writeArchivePayload(rootFS *os.Root, root string, existing []string, out io.Writer, layers archiveLayers) error {
	tw, gz := layers(out)
	writer := backupWriter{tw: tw, rootFS: rootFS, root: root}
	var addErr error
	for _, name := range existing {
		if addErr = writer.addPath(name); addErr != nil {
			break
		}
	}
	return errors.Join(addErr, tw.Close(), gz.Close())
}
