package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/dotcommander/pan/internal/config"
)

func TestConfigPrintUsesReadOnlyLoaderOutsideGitRepo(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	var out, errOut bytes.Buffer
	readOnlyCalled := false
	writeCalled := false
	deps := Deps{
		Out: &out,
		Err: &errOut,
		LoadConfig: func() (config.Config, error) {
			writeCalled = true
			return config.Default(), nil
		},
		LoadReadOnlyConfig: func() (config.Config, error) {
			readOnlyCalled = true
			return config.Default(), nil
		},
	}
	if err := Run(t.Context(), []string{"--repo", dir, "config", "print"}, deps); err != nil {
		t.Fatalf("config print failed outside git repo: %v", err)
	}
	if !readOnlyCalled || writeCalled {
		t.Fatalf("readOnlyCalled=%v writeCalled=%v", readOnlyCalled, writeCalled)
	}
}

func TestContextInitRejectsSymlinkedGitHooks(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	outside := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, ".git", "hooks")); err != nil {
		t.Skip(err)
	}
	if _, err := runContextInit(root, false, false, false); err == nil {
		t.Fatal("expected symlinked .git/hooks to be rejected")
	}
}
