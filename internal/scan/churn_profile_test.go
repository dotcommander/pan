package scan

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestClassifyChurnProfile(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name          string
		linesChanged  int
		afterCreation int
		commits       int
		fixTouches    int
		want          string
	}{
		{"single commit stable", 500, 0, 1, 0, ChurnProfileStable},
		{"zero commits stable", 0, 0, 0, 0, ChurnProfileStable},
		{"creation dominated large file", 1500, 100, 3, 0, ChurnProfileCreationDominated},
		{"exact fifth boundary creation dominated", 500, 100, 2, 0, ChurnProfileCreationDominated},
		{"recurring fixes", 200, 120, 3, 2, ChurnProfileRecurringFixes},
		{"reworked few large visits", 200, 150, 3, 0, ChurnProfileReworked},
		{"evolving default", 200, 80, 4, 1, ChurnProfileEvolving},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := ClassifyChurnProfile(tc.linesChanged, tc.afterCreation, tc.commits, tc.fixTouches); got != tc.want {
				t.Fatalf("ClassifyChurnProfile(%d,%d,%d,%d) = %q, want %q",
					tc.linesChanged, tc.afterCreation, tc.commits, tc.fixTouches, got, tc.want)
			}
		})
	}
}

func TestChangesDecomposesCreationChurnOwnershipAndStaleMarkers(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("Git history integration")
	}
	root := t.TempDir()
	runGitEnv := func(date time.Time, email string, args ...string) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = root
		ts := date.UTC().Format(time.RFC3339)
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=tester", "GIT_AUTHOR_EMAIL="+email,
			"GIT_COMMITTER_NAME=tester", "GIT_COMMITTER_EMAIL="+email,
			"GIT_AUTHOR_DATE="+ts, "GIT_COMMITTER_DATE="+ts,
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	runGitEnv(time.Now().AddDate(0, -14, 0), "alice@example.com", "init", "-q")

	oldDate := time.Now().UTC().AddDate(0, 0, -400)
	recent1 := time.Now().UTC().AddDate(0, 0, -5)
	recent2 := time.Now().UTC().AddDate(0, 0, -3)

	// Creation-dominated file: 150 lines created in old commit? Put in window to verify creation exclusion.
	var big strings.Builder
	big.WriteString("package app\n// TODO: ancient debt\n")
	for range 40 {
		big.WriteString("var _ = 1\n")
	}
	writeTree(t, root, map[string]string{"legacy.go": big.String()})
	runGitEnv(oldDate, "alice@example.com", "add", "legacy.go")
	runGitEnv(oldDate, "alice@example.com", "commit", "-qm", "init legacy")

	writeTree(t, root, map[string]string{"born.go": big.String()})
	runGitEnv(recent1, "alice@example.com", "add", "born.go")
	runGitEnv(recent1, "alice@example.com", "commit", "-qm", "add born")

	writeTree(t, root, map[string]string{"born.go": big.String() + "// one tweak\n"})
	runGitEnv(recent2, "alice@example.com", "add", "born.go")
	runGitEnv(recent2, "alice@example.com", "commit", "-qm", "tweak born")

	report := Changes(t.Context(), root, 30, 0, time.Now().UTC())
	if !report.GitAvailable {
		t.Fatalf("expected git available: %+v", report)
	}
	byPath := map[string]FileChurn{}
	for _, entry := range report.TopFiles {
		byPath[entry.Path] = entry
	}
	born, ok := byPath["born.go"]
	if !ok {
		t.Fatalf("missing born.go: %+v", report.TopFiles)
	}
	if born.ChurnProfile != ChurnProfileCreationDominated || born.AfterCreation != 1 || born.AuthorCount != 1 || born.TopAuthorShare != 1 {
		t.Fatalf("born.go = %+v, want creation-dominated single author", born)
	}
	legacy, ok := byPath["legacy.go"]
	if !ok {
		t.Fatalf("missing stale marker file legacy.go: %+v", report.TopFiles)
	}
	if legacy.StaleMarkers != 1 || legacy.OldestMarkerDays < 365 {
		t.Fatalf("legacy.go = %+v, want 1 stale marker >= 365d", legacy)
	}
	_ = filepath.Clean(root)
}
