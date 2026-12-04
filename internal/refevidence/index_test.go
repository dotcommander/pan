package refevidence

import (
	"context"
	"testing"

	"github.com/dotcommander/pan/internal/analyze"
)

func TestIndependentReferenceProjections(t *testing.T) {
	t.Parallel()
	snap := analyze.Snapshot{Files: []analyze.File{
		{Path: "source.go", Language: analyze.LanguageGo},
		{Path: "source_test.go", Language: analyze.LanguageGo},
		{Path: "unicode.py", Language: analyze.LanguagePython},
	}, Captured: map[string][]byte{
		"source.go":      []byte("package p\n// shared shared\nvar text = `shared café café`\nfunc shared() {}\nfunc duplicate() {}\n"),
		"source_test.go": []byte("package p\nfunc duplicate() { shared() }\n"),
		"unicode.py":     []byte("café café shared"),
	}}
	index, err := New(context.Background(), snap)
	if err != nil {
		t.Fatal(err)
	}
	ascii, err := NewGo(context.Background(), snap)
	if err != nil {
		t.Fatal(err)
	}
	if got := ascii.ASCII("shared"); got != (Counts{Source: 4, Tests: 1}) {
		t.Fatalf("ASCII = %+v", got)
	}
	if index.ascii != nil || ascii.unicode != nil {
		t.Fatal("text projections constructed unrelated maps")
	}
	if _, ok := index.UnicodeWords("unicode.py")["café"]; !ok {
		t.Fatal("missing Unicode word")
	}
	if len(index.UnicodeWords("unicode.py")) != 2 {
		t.Fatal("Unicode projection must count membership")
	}
	index, err = NewGoSyntax(context.Background(), snap)
	if err != nil {
		t.Fatal(err)
	}
	if index.ascii != nil || index.unicode != nil {
		t.Fatal("AST projection tokenized source text")
	}
	if err := index.IndexGo(context.Background()); err != nil {
		t.Fatal(err)
	}
	occurrences, declarations := index.AST("shared")
	if occurrences != (Counts{Source: 1, Tests: 1}) || declarations != (Counts{Source: 1}) {
		t.Fatalf("AST shared = %+v %+v", occurrences, declarations)
	}
	occurrences, declarations = index.AST("duplicate")
	if occurrences != (Counts{Source: 1, Tests: 1}) || declarations != occurrences {
		t.Fatalf("duplicate declarations = %+v %+v", occurrences, declarations)
	}
}

func TestReferenceCaptureBoundaries(t *testing.T) {
	t.Parallel()
	snap := analyze.Snapshot{Files: []analyze.File{{Path: "empty.go", Language: analyze.LanguageGo}}, Captured: map[string][]byte{"empty.go": {}, "unadmitted.go": []byte("Hidden")}}
	index, err := NewGo(context.Background(), snap)
	if err != nil {
		t.Fatal(err)
	}
	if !index.HasGoFiles() || index.ASCII("Hidden") != (Counts{}) {
		t.Fatal("empty or filtered capture changed eligibility")
	}
	delete(snap.Captured, "empty.go")
	if _, err := NewGo(context.Background(), snap); err == nil {
		t.Fatal("missing capture succeeded")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := NewGo(ctx, snap); err == nil {
		t.Fatal("cancellation ignored")
	}
}

func TestMalformedSyntaxNeverPublishesPartialCounts(t *testing.T) {
	t.Parallel()
	snap := analyze.Snapshot{Files: []analyze.File{{Path: "broken.go", Language: analyze.LanguageGo}}, Captured: map[string][]byte{"broken.go": []byte("package p\nfunc broken(")}}
	index, err := NewGoSyntax(context.Background(), snap)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := index.IndexGo(context.Background()); err == nil {
			t.Fatal("malformed syntax published usable reference counts")
		}
	}
}
