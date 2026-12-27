package scan

import (
	"context"
	"strconv"
	"strings"
	"time"
)

// ChurnPressureFloor is the post-creation line churn at which a file counts
// as under change pressure for profile classification and review ranking.
const ChurnPressureFloor = 120

// Deterministic churn profile labels describing how a file accumulated its
// change volume inside the inspected history window.
const (
	ChurnProfileStable            = "stable"
	ChurnProfileCreationDominated = "creation-dominated"
	ChurnProfileRecurringFixes    = "recurring-fixes"
	ChurnProfileReworked          = "reworked"
	ChurnProfileEvolving          = "evolving"
)

// changeNumstatFormat carries commit hash, committer date (ISO 8601), author
// email, and subject separated by commitFieldSep.
const changeNumstatFormat = "--pretty=format:%H\x1f%cI\x1f%ae\x1f%s"

// ClassifyChurnProfile labels how a file accumulated its churn over the
// history window using post-creation line volume rather than raw commits.
func ClassifyChurnProfile(linesChanged, afterCreation, commits, fixTouches int) string {
	switch {
	case commits <= 1:
		return ChurnProfileStable
	case linesChanged > 0 && afterCreation*5 <= linesChanged:
		return ChurnProfileCreationDominated
	case fixTouches >= 2 && commits >= 3:
		return ChurnProfileRecurringFixes
	case afterCreation >= ChurnPressureFloor && commits <= 3:
		return ChurnProfileReworked
	default:
		return ChurnProfileEvolving
	}
}

type numstatFile struct {
	path    string
	added   int
	deleted int
	binary  bool
}

// gitCreationCommits maps each relative path to the newest commit that added
// it over full history. When unavailable, an empty map degrades conservatively
// so churn counts as post-creation pressure.
func gitCreationCommits(ctx context.Context, root string) map[string]string {
	out, err := readGitBounded(
		ctx, root, maxGitOutputBytes,
		"-c", "core.quotepath=off",
		"log",
		"--diff-filter=A",
		"--name-only",
		"--no-renames",
		"--relative",
		"--pretty=format:%H",
		"--", ".",
	)
	if err != nil || out == "" {
		return map[string]string{}
	}
	creation := make(map[string]string)
	commit := ""
	for _, raw := range strings.Split(out, "\n") {
		line := strings.TrimRight(raw, "\r")
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if hashPattern.MatchString(trimmed) {
			commit = trimmed
			continue
		}
		if commit == "" {
			continue
		}
		if _, seen := creation[trimmed]; !seen {
			creation[trimmed] = commit
		}
	}
	return creation
}

// gitChangeNumstatLog runs one bounded non-merge numstat log walk confined
// to root with a fully literal argument vector.
func gitChangeNumstatLog(ctx context.Context, root string) (string, error) {
	return readGitBounded(
		ctx, root, maxGitOutputBytes,
		"-c", "core.quotepath=off",
		"log",
		changeLogWalkBound,
		"--no-merges",
		"--numstat",
		"--no-renames",
		"--relative",
		changeNumstatFormat,
		"--", ".",
	)
}

// parseChangeNumstatLog splits the numstat git log stream into commit records.
// Each header is "<hash>\x1f<committer date>\x1f<author email>\x1f<subject>".
func parseChangeNumstatLog(out string) []changeCommit {
	var commits []changeCommit
	current := -1
	for _, raw := range strings.Split(out, "\n") {
		line := strings.TrimRight(raw, "\r")
		if line == "" {
			continue
		}
		if hash, rest, found := strings.Cut(line, string(commitFieldSep)); found && hashPattern.MatchString(hash) {
			date, afterDate, _ := strings.Cut(rest, string(commitFieldSep))
			author, subject, _ := strings.Cut(afterDate, string(commitFieldSep))
			author = strings.TrimSpace(author)
			if author == "" {
				author = "unknown"
			}
			commits = append(commits, changeCommit{
				hash:    hash,
				when:    commitTime(date),
				author:  author,
				subject: subject,
			})
			current = len(commits) - 1
			continue
		}
		if current < 0 {
			continue
		}
		if entry, ok := parseNumstatLine(line); ok {
			commits[current].files = append(commits[current].files, entry)
		}
	}
	return commits
}

func parseNumstatLine(line string) (numstatFile, bool) {
	parts := strings.SplitN(line, "\t", 3)
	if len(parts) != 3 {
		return numstatFile{}, false
	}
	path := numstatPath(parts[2])
	if path == "" {
		return numstatFile{}, false
	}
	if parts[0] == "-" || parts[1] == "-" {
		return numstatFile{path: path, binary: true}, true
	}
	added, errA := strconv.Atoi(parts[0])
	deleted, errD := strconv.Atoi(parts[1])
	if errA != nil || errD != nil || added < 0 || deleted < 0 {
		return numstatFile{}, false
	}
	return numstatFile{path: path, added: added, deleted: deleted}, true
}

func numstatPath(field string) string {
	field = strings.TrimSpace(field)
	if !strings.Contains(field, " => ") && !strings.Contains(field, "{") {
		return field
	}
	if strings.Contains(field, " => ") && !strings.Contains(field, "{") {
		idx := strings.LastIndex(field, " => ")
		return strings.TrimSpace(field[idx+4:])
	}
	open := strings.IndexByte(field, '{')
	closeIdx := strings.IndexByte(field, '}')
	if open < 0 || closeIdx <= open {
		return field
	}
	before := field[:open]
	after := field[closeIdx+1:]
	inside := field[open+1 : closeIdx]
	_, right, ok := strings.Cut(inside, " => ")
	if !ok {
		return field
	}
	return strings.ReplaceAll(before+strings.TrimSpace(right)+after, "//", "/")
}

func authorOwnershipStats(authors map[string]int) (int, float64) {
	total, top := 0, 0
	for _, count := range authors {
		total += count
		if count > top {
			top = count
		}
	}
	if total == 0 {
		return 0, 0
	}
	return len(authors), float64(top) / float64(total)
}

func referenceNow(asOf time.Time) time.Time {
	if asOf.IsZero() {
		return time.Now().UTC()
	}
	return asOf.UTC()
}
