package improve

import (
	"context"
	"strings"
	"testing"

	"github.com/dotcommander/pan/internal/analyze"
)

func TestDeadCodeReferenceProjectionParity(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeFile(t, root, "source.go", "package p\n// unused appears in comments\nvar Text = `unused`\nfunc unused() {}\nfunc duplicate() {}\nfunc tested() {}\nfunc café() {}\n")
	writeFile(t, root, "other.go", "package q\nfunc duplicate() {}\n")
	writeFile(t, root, "source_test.go", "package p\nfunc TestUse() { tested(); café() }\n")
	dead, err := DetectDeadSymbols(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(dead) != 3 || dead[0].Name != "duplicate" || dead[1].Name != "duplicate" || dead[2].Name != "unused" {
		t.Fatalf("dead declarations = %+v", dead)
	}
}

func TestDeadCodeRefusesIncompleteGoCoverage(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeFile(t, root, "source.go", "package p\nfunc unused() {}\n")
	writeFile(t, root, "broken.go", "package p\nfunc broken(")
	if _, err := DetectDeadSymbols(root, nil); err == nil {
		t.Fatal("malformed Go source allowed deletion evidence")
	}
}

func TestDeadCodeProposalUsesCapturedBytesAndInventory(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name, source string
		changes      int
	}{
		{"replacement", "package p\nfunc unused() {}\nfunc Keep() {}\n", 1},
		{"empty result", "package p\nfunc Keep() {}\n", 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			writeFile(t, root, "source.go", test.source)
			capture, err := captureModule(context.Background(), root, nil)
			if err != nil {
				t.Fatal(err)
			}
			writeFile(t, root, "source.go", "package changed\nfunc AddedLater() {}\n")
			writeFile(t, root, "later.go", "package p\nfunc additional() {}\n")
			proposal, err := proposeCapturedDeadCode(context.Background(), capture)
			if err != nil {
				t.Fatal(err)
			}
			if len(proposal.Changes) != test.changes {
				t.Fatalf("proposal = %+v", proposal)
			}
			if test.changes > 0 {
				if !strings.Contains(proposal.Changes[0].NewContents, "func Keep()") || strings.Contains(proposal.Changes[0].NewContents, "AddedLater") {
					t.Fatalf("proposal used live replacement: %+v", proposal.Changes)
				}
			} else if len(proposal.Checked) != 1 || proposal.Checked[0] != "source.go" {
				t.Fatalf("proposal re-listed inventory: %+v", proposal.Checked)
			}
		})
	}
}

func TestDeadCodeSnapshotRefusesIncompleteOrMissingEvidence(t *testing.T) {
	t.Parallel()
	for _, snapshot := range []analyze.Snapshot{
		{Status: analyze.Status{Complete: false}},
		{Status: analyze.Status{Complete: true}, Files: []analyze.File{{Path: "missing.go", Language: analyze.LanguageGo}}},
		{Status: analyze.Status{Complete: true}, Files: []analyze.File{{Path: "broken.go", Language: analyze.LanguageGo}}, Captured: map[string][]byte{"broken.go": []byte("package p\nfunc broken(")}},
	} {
		if _, err := indexModule(context.Background(), snapshot); err == nil {
			t.Fatal("incomplete evidence accepted")
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := ProposeDeadCodeContext(ctx, t.TempDir(), nil); err == nil {
		t.Fatal("proposal ignored cancellation")
	}
}
