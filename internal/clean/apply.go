package clean

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/dotcommander/pan/internal/atomicfile"
	"github.com/dotcommander/pan/internal/repo"
)

// Action status labels shared by results and the manifest.
const (
	statusPlanned = "planned"
	statusOK      = "ok"
	statusFailed  = "failed"
	statusSkipped = "skipped"
	statusNotRun  = "not_run"
)

// Permission bits for created directories and written files.
const (
	dirPerm  os.FileMode = 0o750
	filePerm os.FileMode = 0o600
)

// ApplyCounts summarizes one apply run.
type ApplyCounts struct {
	Executed int `json:"executed"`
	Skipped  int `json:"skipped"`
	Failed   int `json:"failed"`
	NotRun   int `json:"not_run"`
}

// ActionResult records the outcome of one planned action.
type ActionResult struct {
	Category string `json:"category"`
	Kind     string `json:"kind"`
	Display  string `json:"display"`
	Status   string `json:"status"` // planned | ok | failed | skipped | not_run
	Source   string `json:"source,omitempty"`
	Target   string `json:"target,omitempty"`
	Error    string `json:"error,omitempty"`
}

// ManifestAction is one executed (or failed) action in the manifest.
type ManifestAction struct {
	Category string `json:"category"`
	Kind     string `json:"kind"`
	Source   string `json:"source,omitempty"`
	Target   string `json:"target,omitempty"`
	Status   string `json:"status"`
	Error    string `json:"error,omitempty"`
}

// Manifest is the durable record written beside the backup after a
// confirmed apply: what was backed up, what ran, and what each action did.
type Manifest struct {
	Schema     string           `json:"schema"`
	Created    time.Time        `json:"created"`
	Repository string           `json:"repository"`
	Backup     string           `json:"backup,omitempty"`
	BackedUp   int              `json:"backed_up"`
	Actions    []ManifestAction `json:"actions"`
	Summary    ApplyCounts      `json:"summary"`
}

// Apply executes the action list. Without confirm it is a pure dry-run:
// nothing is written, no backup is created, and every actionable step is
// reported as planned. With confirm it backs up every existing touched path
// into a tar.gz archive, executes the actions in order (stopping at the
// first failure), and writes the JSON manifest beside the backup.
func Apply(ctx context.Context, opts Options, actions []Action, confirm bool) (ApplyResult, error) {
	return applyWithManifest(ctx, opts, actions, confirm, writeManifest)
}

func applyWithManifest(ctx context.Context, opts Options, actions []Action, confirm bool, persist func(Options, time.Time, string, int, ApplyResult) (string, error)) (ApplyResult, error) {
	opts, err := opts.Resolved()
	if err != nil {
		return ApplyResult{}, err
	}
	result := ApplyResult{Schema: ApplySchema, Path: opts.Root, Confirmed: confirm}
	if len(actions) == 0 {
		result.Note = "nothing to clean up"
		return result, nil
	}
	if !confirm {
		planDryRun(&result, actions)
		return result, nil
	}

	if ctxErr := ctx.Err(); ctxErr != nil {
		return result, ctxErr
	}

	if err := validateActions(opts.Root, slashClean(opts.Rules.ArchiveDir), actions); err != nil {
		return result, fmt.Errorf("backup failed, nothing was changed: %w", err)
	}
	rootFS, rootErr := os.OpenRoot(opts.Root)
	if rootErr != nil {
		return result, fmt.Errorf("open scan root: %w", rootErr)
	}
	defer func() { _ = rootFS.Close() }()

	now := opts.now()
	targets := CollectTargets(actions)
	backup, backedUp, err := CreateBackup(opts.Root, slashClean(opts.Rules.ArchiveDir), targets, now)
	result.Backup, result.BackedUp = backup, backedUp
	if err != nil {
		return result, fmt.Errorf("backup failed, nothing was changed: %w", err)
	}
	if _, prepErr := prepareArchiveDir(opts.Root, slashClean(opts.Rules.ArchiveDir)); prepErr != nil {
		return result, fmt.Errorf("prepare manifest directory: %w", prepErr)
	}
	manifestRel, absManifest, err := resolveManifestPath(opts, now, backup)
	if err != nil {
		return result, fmt.Errorf("manifest path: %w", err)
	}
	var planned ApplyResult
	planned.Path = result.Path
	planDryRun(&planned, actions)
	if initErr := writeManifestAt(absManifest, opts, now, backup, backedUp, planned, true); initErr != nil {
		return result, fmt.Errorf("write initial manifest: %w", initErr)
	}
	result.Manifest = manifestRel

	cancelErr := executeAll(ctx, &result, opts.Root, rootFS, actions)

	manifestPath, manifestErr := persist(opts, now, backup, backedUp, result)
	result.Manifest = manifestPath
	var actionErr error
	for _, action := range result.Actions {
		if action.Status == statusFailed {
			actionErr = errors.Join(actionErr, errors.New(action.Error))
		}
	}
	if manifestErr != nil {
		manifestErr = fmt.Errorf("write manifest: %w", manifestErr)
	}
	return result, errors.Join(actionErr, cancelErr, ctx.Err(), manifestErr)
}

// planDryRun records every action as planned (or skipped for manual-review
// comments) without touching anything.
func planDryRun(result *ApplyResult, actions []Action) {
	for _, a := range actions {
		status := statusPlanned
		if a.Comment {
			status = statusSkipped
			result.Counts.Skipped++
		}
		result.Actions = append(result.Actions, ActionResult{
			Category: a.Category, Kind: string(a.Kind), Display: a.Display,
			Status: status, Source: a.Source, Target: a.Target,
		})
	}
	result.Note = "dry-run: re-run with --confirm to back up and apply"
}

// executeAll runs the confirmed action sequence in order, stopping at the
// first failure or context cancellation, and recording every outcome.
func executeAll(ctx context.Context, result *ApplyResult, root string, rootFS *os.Root, actions []Action) error {
	stopped := false
	var cancelErr error
	for _, a := range actions {
		entry := ActionResult{Category: a.Category, Kind: string(a.Kind), Display: a.Display, Source: a.Source, Target: a.Target}
		switch {
		case stopped:
			markNotRun(&entry, &result.Counts, a)
		case a.Comment:
			entry.Status = statusSkipped
			result.Counts.Skipped++
		default:
			if err := ctx.Err(); err != nil {
				stopped = true
				cancelErr = err
				markNotRun(&entry, &result.Counts, a)
				entry.Error = err.Error()
				break
			}
			stopped = executeOne(ctx, root, rootFS, a, &entry, &result.Counts)
		}
		result.Actions = append(result.Actions, entry)
	}
	return cancelErr
}

// markNotRun records a post-failure action: manual-review comments stay
// skipped, every other action is recorded not_run.
func markNotRun(entry *ActionResult, counts *ApplyCounts, a Action) {
	if a.Comment {
		entry.Status = statusSkipped
		counts.Skipped++
		return
	}
	entry.Status = statusNotRun
	counts.NotRun++
}

// executeOne runs one actionable step and records its outcome; it reports
// whether execution must stop.
func executeOne(ctx context.Context, root string, rootFS *os.Root, a Action, entry *ActionResult, counts *ApplyCounts) bool {
	target, moved, err := runAction(ctx, root, rootFS, a)
	if err != nil {
		entry.Status, entry.Error = statusFailed, err.Error()
		counts.Failed++
		return true
	}
	entry.Status = statusOK
	if moved {
		entry.Target = target
	}
	counts.Executed++
	return false
}

// runAction executes one non-comment action. Moves run through executeMove
// and report their actual destination; every other kind runs through
// executeAction.
func runAction(ctx context.Context, root string, rootFS *os.Root, a Action) (target string, moved bool, err error) {
	if a.Kind == KindMove {
		dst, moveErr := executeMove(root, rootFS, a)
		return dst, true, moveErr
	}
	return "", false, executeAction(ctx, root, rootFS, a)
}

// executeAction runs mkdir, remove, and git actions. Every path is
// validated against the scan root and executed through rootFS; git runs as
// one direct argv command, never through a shell.
func executeAction(ctx context.Context, root string, rootFS *os.Root, a Action) error {
	switch a.Kind {
	case KindMkdir:
		if _, err := safeJoin(root, a.Target); err != nil {
			return err
		}
		rel := filepath.FromSlash(slashClean(a.Target))
		if mkErr := rootFS.MkdirAll(rel, dirPerm); mkErr != nil {
			return fmt.Errorf("create directory: %w", mkErr)
		}
		return nil
	case KindRemove:
		if _, err := safeJoin(root, a.Target); err != nil {
			return err
		}
		rel := filepath.FromSlash(slashClean(a.Target))
		if _, statErr := rootFS.Lstat(rel); statErr != nil {
			return fmt.Errorf("remove %s: %w", a.Target, statErr)
		}
		if rmErr := rootFS.RemoveAll(rel); rmErr != nil {
			return fmt.Errorf("remove %s: %w", a.Target, rmErr)
		}
		return nil
	case KindMove:
		// Moves execute through executeMove, which resolves and reports
		// the actual destination; routing one here would lose that result.
		return errors.New("move actions execute through executeMove")
	case KindGit:
		if err := validateGitAction(root, a); err != nil {
			return err
		}
		if _, gitErr := gitRun(ctx, root, a.Argv[1:]...); gitErr != nil {
			return gitErr
		}
		return nil
	case KindReview:
		return errors.New("review actions are never executed")
	default:
		return fmt.Errorf("unsupported action kind %q", a.Kind)
	}
}

// executeMove moves Source to Target on the filesystem via rootFS. Destination
// directories are created, and an existing destination is never
// overwritten: the target is suffixed -1, -2, ... until free. The actual
// destination is returned.
func executeMove(root string, rootFS *os.Root, a Action) (string, error) {
	if _, err := safeJoin(root, a.Source); err != nil {
		return "", err
	}
	if _, err := safeJoin(root, a.Target); err != nil {
		return "", err
	}
	srcRel := filepath.FromSlash(slashClean(a.Source))
	dstRel := filepath.FromSlash(slashClean(a.Target))
	info, statErr := rootFS.Lstat(srcRel)
	if statErr != nil {
		return "", fmt.Errorf("move %s: %w", a.Source, statErr)
	}
	if mkErr := rootFS.MkdirAll(filepath.Dir(dstRel), dirPerm); mkErr != nil {
		return "", fmt.Errorf("create destination directory: %w", mkErr)
	}
	if !info.IsDir() {
		for attempt := 0; attempt < 1000; attempt++ {
			candidate, uniqErr := uniquePathInRoot(rootFS, dstRel)
			if uniqErr != nil {
				return "", fmt.Errorf("move %s: %w", a.Source, uniqErr)
			}
			linkErr := rootFS.Link(srcRel, candidate)
			if linkErr == nil {
				if rmErr := rootFS.Remove(srcRel); rmErr != nil {
					_ = rootFS.Remove(candidate)
					return "", fmt.Errorf("move %s: %w", a.Source, rmErr)
				}
				return filepath.ToSlash(candidate), nil
			}
			if !os.IsExist(linkErr) {
				return "", fmt.Errorf("move %s: %w", a.Source, linkErr)
			}
		}
		return "", fmt.Errorf("move %s: exhausted non-overwriting destination slots", a.Source)
	}
	candidate, uniqErr := uniquePathInRoot(rootFS, dstRel)
	if uniqErr != nil {
		return "", fmt.Errorf("move %s: %w", a.Source, uniqErr)
	}
	if renameErr := rootFS.Rename(srcRel, candidate); renameErr != nil {
		return "", fmt.Errorf("move %s: %w", a.Source, renameErr)
	}
	return filepath.ToSlash(candidate), nil
}

func resolveManifestPath(opts Options, now time.Time, backup string) (string, string, error) {
	var manifestRel string
	if backup != "" && strings.HasSuffix(backup, ".tar.gz") {
		stem := strings.TrimSuffix(path.Base(backup), ".tar.gz")
		manifestRel = path.Join(slashClean(opts.Rules.ArchiveDir), stem+".manifest.json")
	} else {
		manifestRel = path.Join(slashClean(opts.Rules.ArchiveDir), backupPrefix+now.Format("20060102-150405")+".manifest.json")
	}
	absManifest, err := safeJoin(opts.Root, manifestRel)
	if err != nil {
		return "", "", err
	}
	absManifest, err = uniquePath(absManifest)
	if err != nil {
		return "", "", err
	}
	rel, relErr := filepath.Rel(opts.Root, absManifest)
	if relErr != nil {
		return "", "", relErr
	}
	return filepath.ToSlash(rel), absManifest, nil
}

// writeManifest persists the durable apply record beside the backup and
// returns its slash-relative path.
func writeManifest(opts Options, now time.Time, backup string, backedUp int, result ApplyResult) (string, error) {
	var manifestRel, absManifest string
	var err error
	if result.Manifest != "" {
		manifestRel = result.Manifest
		absManifest, err = safeJoin(opts.Root, manifestRel)
		if err != nil {
			return "", fmt.Errorf("manifest path: %w", err)
		}
		if writeErr := writeManifestAt(absManifest, opts, now, backup, backedUp, result, false); writeErr != nil {
			return manifestRel, writeErr
		}
		return manifestRel, nil
	}
	manifestRel, absManifest, err = resolveManifestPath(opts, now, backup)
	if err != nil {
		return "", fmt.Errorf("manifest path: %w", err)
	}
	if writeErr := writeManifestAt(absManifest, opts, now, backup, backedUp, result, true); writeErr != nil {
		return manifestRel, writeErr
	}
	return manifestRel, nil
}

func writeManifestAt(absManifest string, opts Options, now time.Time, backup string, backedUp int, result ApplyResult, exclusive bool) error {
	manifest := Manifest{
		Schema: ManifestSchema, Created: now, Repository: result.Path,
		Backup: backup, BackedUp: backedUp, Summary: result.Counts,
	}
	for _, a := range result.Actions {
		manifest.Actions = append(manifest.Actions, ManifestAction{
			Category: a.Category, Kind: a.Kind, Source: a.Source,
			Target: a.Target, Status: a.Status, Error: a.Error,
		})
	}
	data, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return fmt.Errorf("encode manifest: %w", err)
	}
	payload := append(data, '\n')
	if exclusive {
		if writeErr := atomicfile.WriteNew(absManifest, payload, filePerm); writeErr != nil {
			return fmt.Errorf("write manifest: %w", writeErr)
		}
		return nil
	}
	if writeErr := atomicfile.WriteWithOptions(absManifest, payload, filePerm, atomicfile.Options{ParentMode: dirPerm, ExactMode: true}); writeErr != nil {
		return fmt.Errorf("write manifest: %w", writeErr)
	}
	return nil
}

// safeJoin resolves a slash-relative action path under root, rejecting
// empty, absolute, parent-escaping, and .git-touching paths. This is the
// single path-safety gate every mutation passes through.
func safeJoin(root, rel string) (string, error) {
	if rel == "" {
		return "", errors.New("empty path")
	}
	// Reject foreign-platform delimiters too, so plans remain safe when moved
	// between hosts. Validate the native result independently after joining.
	normalized := strings.ReplaceAll(rel, "\\", "/")
	cleaned := filepath.Clean(filepath.FromSlash(normalized))
	if cleaned == "." || filepath.IsAbs(cleaned) || filepath.VolumeName(cleaned) != "" || strings.Contains(normalized, ":") || strings.HasPrefix(normalized, "/") {
		return "", fmt.Errorf("path %q escapes or targets the scan root", rel)
	}
	for _, component := range strings.Split(normalized, "/") {
		if component == parentDir {
			return "", fmt.Errorf("path %q traverses a parent directory", rel)
		}
	}
	joined, _, err := repo.JoinRelativeFile(root, cleaned)
	if err != nil {
		return "", fmt.Errorf("path %q escapes the scan root", rel)
	}
	parts := strings.Split(filepath.ToSlash(cleaned), "/")
	for _, component := range parts {
		if strings.EqualFold(component, gitDirName) {
			return "", fmt.Errorf("path %q touches the git directory", rel)
		}
	}
	if err := repo.RejectSymlinks(root, cleaned, false); err != nil {
		return "", err
	}
	return joined, nil
}
