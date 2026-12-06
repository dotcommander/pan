package cli_test

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/dotcommander/pan/internal/cli"
)

func TestScanDiffRejectsNegativeTop(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	deps := newTestDeps(&out)
	err := cli.Run(context.Background(), []string{"--repo", basicGoRepo(), "scan", "diff", "--top", "-1"}, deps)
	if err == nil || !strings.Contains(err.Error(), "--top") {
		t.Fatalf("err = %v, want --top rejection", err)
	}
}

func TestScanDiffHelpDocumentsRangeGrammar(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	deps := newTestDeps(&out)
	if err := cli.Run(context.Background(), []string{"scan", "diff", "--help"}, deps); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"A..B", "working tree", "R..HEAD"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("help missing %q:\n%s", want, out.String())
		}
	}
}

func TestScanDiffRejectsInvalidRevisionBeforeSnapshot(t *testing.T) {
	t.Parallel()
	for _, rev := range []string{"", "HEAD", "HEAD~1..HEAD"} {
		if err := (cli.DiffCmd{Rev: rev}).Validate(); err != nil {
			t.Fatalf("Validate(%q) = %v, want nil", rev, err)
		}
	}
	cases := []struct {
		rev  string
		want string
	}{
		{rev: "--output=/tmp/evil", want: "invalid revision"},
		{rev: "HEAD...main", want: "symmetric A...B"},
	}
	for _, tc := range cases {
		err := (cli.DiffCmd{Rev: tc.rev}).Validate()
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("Validate(%q) = %v, want %q", tc.rev, err, tc.want)
		}
		var out bytes.Buffer
		deps := newTestDeps(&out)
		runErr := cli.Run(context.Background(), []string{"--repo", "/nonexistent-pan-dogfood-repo", "scan", "diff", "--", tc.rev}, deps)
		if runErr == nil || !strings.Contains(runErr.Error(), tc.want) {
			t.Fatalf("Run(%q) = %v, want %q before snapshot", tc.rev, runErr, tc.want)
		}
	}
}
