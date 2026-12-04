package improve

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestHistoryLoadHasNoWrites(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := HistoryPath(dir)
	ledger := []byte("\n{\"repo_path\":\"/first\"}\n{\"repo_path\":\"/second\"}\n")
	if err := os.WriteFile(path, ledger, 0o600); err != nil {
		t.Fatal(err)
	}
	records, err := NewHistory(path).Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 2 || records[0].RepoPath != "/first" || records[1].RepoPath != "/second" {
		t.Fatalf("records = %#v", records)
	}
	after, err := os.ReadFile(path)
	if err != nil || !reflect.DeepEqual(ledger, after) {
		t.Fatalf("load changed ledger: %v", err)
	}
	files, err := filepath.Glob(filepath.Join(dir, "*"))
	if err != nil || len(files) != 1 {
		t.Fatalf("load created files: %v, %v", files, err)
	}
}

func TestHistoryRejectsTrailingValues(t *testing.T) {
	t.Parallel()
	path := HistoryPath(t.TempDir())
	if err := os.WriteFile(path, []byte("{} {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := NewHistory(path).Load(); err == nil {
		t.Fatal("multiple values on one line accepted")
	}
}
