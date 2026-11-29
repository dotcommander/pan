package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dotcommander/pan/internal/cli"
)

func TestContextMapHTMLRejectsInvalidOptionsBeforeAnalysis(t *testing.T) {
	t.Parallel()
	repo := basicGoRepo()
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"missing output", []string{"--map-format", "html"}, "requires --output"},
		{"local json", []string{"--map-format", "html", "-o", "-", "--json"}, "cannot be combined"},
		{"structured json", []string{"--map-format", "html", "-o", "-", "--json-structured"}, "cannot be combined"},
		{"nonpositive tokens", []string{"--map-format", "html", "-o", "-", "--tokens", "0"}, "--tokens must be greater than zero"},
		{"non-html output", []string{"-o", "map.html"}, "require --map-format html"},
		{"non-html open", []string{"--open"}, "require --map-format html"},
		{"raw open", []string{"--map-format", "html", "-o", "-", "--open"}, "--open requires"},
		{"raw json format", []string{"--format", "json", "context", "map", "--map-format", "html", "-o", "-"}, "raw HTML stdout cannot be combined"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			args := []string{"--repo", repo}
			if tc.name != "raw json format" {
				args = append(args, "context", "map")
			}
			args = append(args, tc.args...)
			var out bytes.Buffer
			err := cli.Run(context.Background(), args, newTestDeps(&out))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Run(%v) = %v, want %q", args, err, tc.want)
			}
			if out.Len() != 0 {
				t.Fatalf("unexpected stdout on validation failure: %q", out.String())
			}
		})
	}
}

func TestContextMapHTMLRawAndFileOutput(t *testing.T) {
	t.Parallel()
	repo := basicGoRepo()
	var raw bytes.Buffer
	if err := cli.Run(context.Background(), []string{"--repo", repo, "context", "map", "--map-format", "html", "-o", "-"}, newTestDeps(&raw)); err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(raw.Bytes(), []byte("<!doctype html>")) || bytes.Contains(raw.Bytes(), []byte("pan pan/v1")) {
		t.Fatalf("raw stdout is not standalone HTML: %.160s", raw.String())
	}

	output := filepath.Join(t.TempDir(), "map-output")
	var out bytes.Buffer
	if err := cli.Run(context.Background(), []string{"--repo", repo, "--format", "json", "context", "map", "--map-format", "html", "-o", output}, newTestDeps(&out)); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	// Separate invocations capture separate snapshots; byte identity applies to
	// equal renderer inputs, not independently captured repository state.
	if !bytes.Contains(body, []byte("<!doctype html>")) {
		t.Fatal("file output is not standalone HTML")
	}
	var envelope struct {
		Command  []string `json:"command"`
		Analysis struct {
			Complete bool `json:"complete"`
		} `json:"analysis"`
		Result struct {
			Output string `json:"output"`
			Format string `json:"format"`
		} `json:"result"`
	}
	if err := json.Unmarshal(out.Bytes(), &envelope); err != nil {
		t.Fatalf("file stdout is not a JSON envelope: %v", err)
	}
	if envelope.Result.Output != output || envelope.Result.Format != "html" || strings.Join(envelope.Command, " ") != "context map" {
		t.Fatalf("wrong metadata envelope: %+v", envelope)
	}
}

func TestContextMapHTMLWriteFailureDoesNotReportSuccess(t *testing.T) {
	t.Parallel()
	output := filepath.Join(t.TempDir(), "absent", "map.html")
	var out bytes.Buffer
	err := cli.Run(context.Background(), []string{"--repo", basicGoRepo(), "context", "map", "-f", "html", "-o", output, "--open"}, newTestDeps(&out))
	if err == nil || !strings.Contains(err.Error(), "write ") {
		t.Fatalf("expected write failure, got %v", err)
	}
	if out.Len() != 0 {
		t.Fatalf("reported success after failed write: %q", out.String())
	}
}
