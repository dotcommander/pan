package clean

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/dotcommander/pan/internal/gitexec"
)

func historyGit(t *testing.T, root, date string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_AUTHOR_NAME=Pan", "GIT_AUTHOR_EMAIL=pan@example.invalid", "GIT_COMMITTER_NAME=Pan", "GIT_COMMITTER_EMAIL=pan@example.invalid")
	if date != "" {
		cmd.Env = append(cmd.Env, "GIT_AUTHOR_DATE="+date, "GIT_COMMITTER_DATE="+date)
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %s: %v", args, out, err)
	}
	return string(out)
}

func historyCommit(t *testing.T, root, date string) {
	t.Helper()
	historyGit(t, root, "", "add", "--all")
	historyGit(t, root, date, "-c", "commit.gpgsign=false", "commit", "-qm", "fixture")
}

func historyFixture(t *testing.T) string {
	t.Helper()
	if testing.Short() {
		t.Skip("uses disposable Git history")
	}
	root := t.TempDir()
	historyGit(t, root, "", "init", "-q", "-b", "main")
	return root
}

func literalStaleness(t *testing.T, root string, opts Options, files []FileInfo) map[string]int {
	t.Helper()
	want := make(map[string]int)
	for _, file := range files {
		out := historyGit(t, root, "", "--literal-pathspecs", "log", "--all", "--no-merges", "-1", "--format=%cI", "--", file.RelPath)
		if out == "" {
			continue
		}
		when, err := time.Parse(time.RFC3339, strings.TrimSpace(out))
		if err != nil {
			t.Fatal(err)
		}
		want[file.RelPath] = int(opts.Now.Sub(when).Hours() / 24)
	}
	return want
}

func TestStalenessOneStreamMatchesLiteralPaths(t *testing.T) {
	t.Parallel()
	root := historyFixture(t)
	paths := []string{"old.go", "nested/space name.go", "nested/tab\tline\n.go", "nested/:(glob)*.go"}
	for _, path := range paths {
		writeTestFile(t, root, path, "old")
	}
	historyCommit(t, root, "2001-01-01T00:00:00Z")
	writeTestFile(t, root, "old.go", "new")
	historyCommit(t, root, "2020-01-01T00:00:00Z")
	writeTestFile(t, root, "nested/space name.go", "skew")
	historyCommit(t, root, "2010-01-01T00:00:00Z")
	writeTestFile(t, root, "nested/.gitignore", "ignored\n")
	writeTestFile(t, root, "nested/ignored", "ignored")
	files := make([]FileInfo, 0, len(paths))
	for _, path := range paths {
		files = append(files, FileInfo{RelPath: path})
	}
	opts := Options{Now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	g := loadGitInfo(context.Background(), root)
	streams := 0
	ctx := context.WithValue(context.Background(), gitCommandFactoryKey{}, func(dir string, args ...string) *exec.Cmd {
		if args[0] == "log" {
			streams++
		}
		return gitexec.Command(dir, args...)
	})
	g.loadStaleness(ctx, root, opts, files)
	if streams != 1 {
		t.Fatalf("staleness log processes = %d, want 1", streams)
	}
	if want := literalStaleness(t, root, opts, files); !reflect.DeepEqual(g.staleDays, want) {
		t.Fatalf("staleness = %v, want %v", g.staleDays, want)
	}
	t.Logf("%d paths matched literal queries with %d staleness stream", len(files), streams)

	nested := filepath.Join(root, "nested")
	nestedGit := loadGitInfo(context.Background(), nested)
	nestedFiles := []FileInfo{{RelPath: "space name.go"}, {RelPath: "tab\tline\n.go"}, {RelPath: ":(glob)*.go"}, {RelPath: "ignored"}}
	nestedGit.loadStaleness(context.Background(), nested, opts, nestedFiles)
	nestedGit.mark(nestedFiles, opts)
	for _, file := range nestedFiles {
		if file.RelPath == "ignored" {
			if !file.Ignored {
				t.Fatal("nested ignored path lost")
			}
			continue
		}
		if !file.Tracked || nestedGit.staleDays["nested/"+file.RelPath] != g.staleDays["nested/"+file.RelPath] {
			t.Fatalf("nested path mismatch: %+v", file)
		}
	}
}

func TestStalenessMergeFallbackMatchesLiteralPaths(t *testing.T) {
	t.Parallel()
	root := historyFixture(t)
	writeTestFile(t, root, "old.go", "old")
	historyCommit(t, root, "2001-01-01T00:00:00Z")
	historyGit(t, root, "", "checkout", "-qb", "branch")
	writeTestFile(t, root, "new.go", "branch")
	historyCommit(t, root, "2020-01-01T00:00:00Z")
	historyGit(t, root, "", "checkout", "-q", "main")
	writeTestFile(t, root, "old.go", "main")
	historyCommit(t, root, "2010-01-01T00:00:00Z")
	historyGit(t, root, "2021-01-01T00:00:00Z", "-c", "commit.gpgsign=false", "merge", "--no-ff", "-qm", "merge", "branch")
	historyGit(t, root, "", "mv", "--", "new.go", "renamed.go")
	historyCommit(t, root, "2005-01-01T00:00:00Z")
	files := []FileInfo{{RelPath: "old.go"}, {RelPath: "renamed.go"}}
	opts := Options{Now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	g := loadGitInfo(context.Background(), root)
	g.loadStaleness(context.Background(), root, opts, files)
	if want := literalStaleness(t, root, opts, files); !reflect.DeepEqual(g.staleDays, want) {
		t.Fatalf("staleness = %v, want %v", g.staleDays, want)
	}
	opts.Rules.MaxHistoryCommits = 100
	g.loadHistory(context.Background(), root, opts, files)
	if g.deleted["new.go"] {
		t.Fatal("rename classified as deletion")
	}
}

func TestHistoryNULFraming(t *testing.T) {
	t.Parallel()
	path := "a\tname\n\x01.go"
	input := fmt.Sprintf("\x001000\x00parent\x00\nD\x00%s\x00\x00", path)
	var got string
	err := readGitHistory(strings.NewReader(input), func(_ time.Time, status, name string) bool {
		got = status + name
		return false
	})
	if err != nil || got != "D"+path {
		t.Fatalf("read = %q, %v", got, err)
	}
}

func TestStalenessStreamOverflowFallsBack(t *testing.T) {
	t.Parallel()
	root := historyFixture(t)
	writeTestFile(t, root, "old.go", "old")
	historyCommit(t, root, "2001-01-01T00:00:00Z")
	files := []FileInfo{{RelPath: "old.go"}}
	opts := Options{Now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	g := loadGitInfo(context.Background(), root)
	fallbacks := 0
	ctx := context.WithValue(context.Background(), gitCommandFactoryKey{}, func(dir string, args ...string) *exec.Cmd {
		if args[0] == "log" {
			return cleanHelperCmd("overflow")
		}
		if args[0] == "--literal-pathspecs" {
			fallbacks++
		}
		return gitexec.Command(dir, args...)
	})
	g.loadStaleness(ctx, root, opts, files)
	if want := literalStaleness(t, root, opts, files); !reflect.DeepEqual(g.staleDays, want) || fallbacks != 1 {
		t.Fatalf("staleness = %v, want %v, fallbacks = %d", g.staleDays, want, fallbacks)
	}
}

func TestDeletionWindowDoesNotLimitStaleness(t *testing.T) {
	t.Parallel()
	root := historyFixture(t)
	deleted := "deleted\twith\nname.go"
	writeTestFile(t, root, "old.go", "old")
	writeTestFile(t, root, deleted, "deleted")
	historyCommit(t, root, "2001-01-01T00:00:00Z")
	if err := os.Remove(filepath.Join(root, deleted)); err != nil {
		t.Fatal(err)
	}
	historyCommit(t, root, "2020-01-01T00:00:00Z")
	writeTestFile(t, root, deleted, "restored")
	files := []FileInfo{{RelPath: "old.go"}, {RelPath: deleted}}
	opts := Options{Now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	opts.Rules.MaxHistoryCommits = 1
	g := loadGitInfo(context.Background(), root)
	g.loadHistory(context.Background(), root, opts, files)
	if !g.deleted[deleted] || g.staleDays["old.go"] == 0 {
		t.Fatalf("deletion = %v, staleness = %v", g.deleted, g.staleDays)
	}
}

func TestStalenessCopyUsesIndependentSourceEvidence(t *testing.T) {
	t.Parallel()
	for _, modified := range []bool{false, true} {
		t.Run(fmt.Sprintf("modified-source-%v", modified), func(t *testing.T) {
			t.Parallel()
			root := historyFixture(t)
			original := strings.Repeat("source content for copy detection\n", 80)
			writeTestFile(t, root, "source.go", original)
			historyCommit(t, root, "2001-01-01T00:00:00Z")
			writeTestFile(t, root, "copy.go", original)
			if modified {
				writeTestFile(t, root, "source.go", original+"source modification\n")
			}
			historyCommit(t, root, "2020-01-01T00:00:00Z")
			statuses := historyGit(t, root, "", "log", "-1", "--find-copies", "--find-copies-harder", "--name-status", "--format=")
			if !strings.Contains(statuses, "C100\tsource.go\tcopy.go") {
				t.Fatalf("copy detector did not observe copy: %q", statuses)
			}
			if modified && !strings.Contains(statuses, "M\tsource.go") {
				t.Fatalf("modified source lacks separate evidence: %q", statuses)
			}
			ctx := context.WithValue(context.Background(), gitCommandFactoryKey{}, func(dir string, args ...string) *exec.Cmd {
				if args[0] == "log" {
					args = append([]string{"log", "--find-copies", "--find-copies-harder"}, args[1:]...)
				}
				return gitexec.Command(dir, args...)
			})
			files := []FileInfo{{RelPath: "source.go"}, {RelPath: "copy.go"}}
			opts := Options{Now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
			g := loadGitInfo(ctx, root)
			g.loadStaleness(ctx, root, opts, files)
			if want := literalStaleness(t, root, opts, files); !reflect.DeepEqual(g.staleDays, want) {
				t.Fatalf("copy staleness = %v, literal queries = %v", g.staleDays, want)
			}
		})
	}
}
