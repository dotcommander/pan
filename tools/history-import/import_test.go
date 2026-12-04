package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestImportPayloadAndLegacy(t *testing.T) {
	t.Parallel()
	for _, layout := range []string{"payload", "legacy", "mixed"} {
		t.Run(layout, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			source, destination := filepath.Join(dir, "source.sqlite"), filepath.Join(dir, "history.jsonl")
			db := seedDB(t, source)
			if _, err := db.Exec("CREATE TABLE runs (jsonl_index INTEGER, payload TEXT, timestamp TEXT, repo_path TEXT, success INTEGER, prep_context_json TEXT)"); err != nil {
				t.Fatal(err)
			}
			for _, index := range []int{7, 2} {
				payload := any(nil)
				if layout == "payload" || (layout == "mixed" && index == 7) {
					payload = fmt.Sprintf(`{"repo_path":"/repo/%d","success":true,"timestamp":"2026-01-01T00:00:00Z","prep":{"tests_added":2},"custom":{"preserve":true}}`, index)
				}
				if _, err := db.Exec("INSERT INTO runs VALUES (?,?,?,?,?,?)", index, payload, "2026-01-01T00:00:00Z", fmt.Sprintf("/repo/%d", index), 1, `{"tests_added":2}`); err != nil {
					t.Fatal(err)
				}
			}
			before, err := os.ReadFile(source)
			if err != nil {
				t.Fatal(err)
			}
			if err := convert(context.Background(), source, destination); err != nil {
				t.Fatal(err)
			}
			after, err := os.ReadFile(source)
			if err != nil || !reflect.DeepEqual(before, after) {
				t.Fatalf("source changed: %v", err)
			}
			data, err := os.ReadFile(destination)
			if err != nil {
				t.Fatal(err)
			}
			lines := strings.Split(strings.TrimSpace(string(data)), "\n")
			if len(lines) != 2 {
				t.Fatalf("lines = %q", lines)
			}
			for i, line := range lines {
				var rec Record
				if err := json.Unmarshal([]byte(line), &rec); err != nil {
					t.Fatal(err)
				}
				if rec.RepoPath != []string{"/repo/2", "/repo/7"}[i] || !rec.Success || rec.Prep.TestsAdded != 2 {
					t.Fatalf("record = %#v", rec)
				}
			}
			info, err := os.Stat(destination)
			if err != nil || info.Mode().Perm() != 0o600 {
				t.Fatalf("mode = %v, %v", info, err)
			}
		})
	}
}

func TestImportRejectsMalformedRowsAndCollision(t *testing.T) {
	t.Parallel()
	for _, bad := range []string{`{"timestamp":"bad"}`, `{"prep":{"tests_added":"bad"}}`, `{"schema":"unsupported"}`, `[]`, `{bad`} {
		t.Run(bad, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			source, destination := filepath.Join(dir, "source.sqlite"), filepath.Join(dir, "history.jsonl")
			db := seedDB(t, source)
			if _, err := db.Exec("CREATE TABLE runs (jsonl_index INTEGER, payload TEXT)"); err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec("INSERT INTO runs VALUES (0, ?), (1, ?)", `{"repo_path":"/good"}`, bad); err != nil {
				t.Fatal(err)
			}
			if err := convert(context.Background(), source, destination); err == nil {
				t.Fatal("malformed record accepted")
			}
			if _, err := os.Stat(destination); !os.IsNotExist(err) {
				t.Fatalf("partial ledger published: %v", err)
			}
			if err := os.WriteFile(destination, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			if err := convert(context.Background(), source, destination); err == nil {
				t.Fatal("collision accepted")
			}
			data, err := os.ReadFile(destination)
			if err != nil || len(data) != 0 {
				t.Fatalf("authoritative ledger replaced: %q, %v", data, err)
			}
		})
	}
}

func TestImportLegacyMalformedContexts(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	source, destination := filepath.Join(dir, "source.sqlite"), filepath.Join(dir, "history.jsonl")
	db := seedDB(t, source)
	if _, err := db.Exec("CREATE TABLE runs (jsonl_index INTEGER, prep_context_json TEXT)"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO runs VALUES (0, ?)", `{"tests_added":"bad"}`); err != nil {
		t.Fatal(err)
	}
	if err := convert(context.Background(), source, destination); err == nil {
		t.Fatal("malformed legacy context accepted")
	}
	if _, err := os.Stat(destination); !os.IsNotExist(err) {
		t.Fatalf("ledger published: %v", err)
	}
}

func seedDB(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}
