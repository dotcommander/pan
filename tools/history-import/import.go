package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

const historySchema = "pan.improve-history/v1"

// convert validates every row before exclusive publication. The source is opened
// read-only and a destination collision never replaces an authoritative ledger.
func convert(ctx context.Context, source, destination string) error {
	if _, err := os.Lstat(destination); err == nil {
		return fmt.Errorf("destination exists: %s", destination)
	} else if !os.IsNotExist(err) {
		return err
	}
	source, err := filepath.Abs(source)
	if err != nil {
		return err
	}
	uri := url.URL{Scheme: "file", Path: source, RawQuery: "mode=ro"}
	db, err := sql.Open("sqlite", uri.String())
	if err != nil {
		return fmt.Errorf("open source: %w", err)
	}
	defer func() { _ = db.Close() }()
	db.SetMaxOpenConns(1)
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return fmt.Errorf("read source: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	columns, err := tableColumns(ctx, tx)
	if err != nil {
		return err
	}
	if !columns["jsonl_index"] {
		return errors.New("history table lacks jsonl_index")
	}
	temp, err := os.CreateTemp(filepath.Dir(destination), ".history-import-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(temp.Name()); _ = temp.Close() }()
	if err := temp.Chmod(0o600); err != nil {
		return err
	}
	if err := writeRecords(ctx, tx, columns, json.NewEncoder(temp)); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := temp.Sync(); err != nil {
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	if err := os.Link(temp.Name(), destination); err != nil {
		return fmt.Errorf("publish history exclusively: %w", err)
	}
	dir, err := os.Open(filepath.Dir(destination))
	if err != nil {
		return fmt.Errorf("history published, open parent: %w", err)
	}
	defer func() { _ = dir.Close() }()
	if err := dir.Sync(); err != nil {
		return fmt.Errorf("history published, sync parent: %w", err)
	}
	return nil
}

func tableColumns(ctx context.Context, tx *sql.Tx) (map[string]bool, error) {
	rows, err := tx.QueryContext(ctx, "PRAGMA table_info(runs)")
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	columns := make(map[string]bool)
	for rows.Next() {
		var cid, required, primaryKey int
		var name, kind string
		var fallback any
		if err := rows.Scan(&cid, &name, &kind, &required, &fallback, &primaryKey); err != nil {
			return nil, err
		}
		columns[name] = true
	}
	return columns, rows.Err()
}

func writeRecords(ctx context.Context, tx *sql.Tx, columns map[string]bool, encoder *json.Encoder) error {
	// Select known columns only. Names are fixed by the converter, never input SQL.
	selected := []string{"jsonl_index"}
	for _, field := range legacyFields {
		if columns[field.column] {
			selected = append(selected, field.column)
		}
	}
	if columns["payload"] {
		selected = append(selected, "payload")
	}
	rows, err := tx.QueryContext(ctx, "SELECT "+strings.Join(selected, ",")+" FROM runs ORDER BY jsonl_index")
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	var previous int64
	first := true
	for rows.Next() {
		values := make([]any, len(selected))
		pointers := make([]any, len(selected))
		for i := range values {
			pointers[i] = &values[i]
		}
		if err := rows.Scan(pointers...); err != nil {
			return err
		}
		index, ok := values[0].(int64)
		if !ok || (!first && index <= previous) {
			return errors.New("invalid or duplicate jsonl_index")
		}
		first, previous = false, index
		data := make(map[string]any, len(selected))
		for i, name := range selected {
			data[name] = values[i]
		}
		record, err := convertRow(data)
		if err != nil {
			return fmt.Errorf("history row %d: %w", index, err)
		}
		if err := encoder.Encode(record); err != nil {
			return err
		}
	}
	return rows.Err()
}

type legacyField struct{ column, wire, kind string }

var legacyFields = []legacyField{
	{"timestamp", "timestamp", "time"}, {"strategy_id", "strategy_id", "string"},
	{"run_type", "run_type", "string"}, {"repo_path", "repo_path", "string"},
	{"branch", "branch", "string"}, {"provider", "provider", "string"}, {"model", "model", "string"},
	{"repo_head", "repo_head", "string"}, {"success", "success", "bool"},
	{"reason", "reason", "string"}, {"outcome", "outcome", "string"},
	{"fee_earned", "fee_earned", "number"}, {"lines_deleted", "lines_deleted", "int"},
	{"lines_added", "lines_added", "int"}, {"net_line_reduction", "net_line_reduction", "int"},
	{"dry_run", "dry_run", "bool"}, {"symbols_deleted", "symbols_deleted", "int"},
	{"symbols_added", "symbols_added", "int"}, {"symbols_modified", "symbols_modified", "int"},
	{"net_symbol_reduction", "net_symbol_reduction", "int"}, {"structural_metrics", "structural_metrics", "bool"},
	{"baseline_coverage", "baseline_coverage", "number"}, {"final_coverage", "final_coverage", "number"},
	{"already_sufficient", "already_sufficient", "bool"},
	{"prep_context_json", "prep", "object"}, {"target_context_json", "target_context", "object"},
	{"refactor_context_json", "refactor_context", "object"}, {"candidate_packet_json", "candidate_packet", "object"},
	{"changed_files_json", "changed_files", "array"},
}

func convertRow(data map[string]any) (map[string]any, error) {
	if payload, ok := data["payload"]; ok && payload != nil {
		text, ok := payload.(string)
		if !ok {
			return nil, errors.New("payload must be text")
		}
		if strings.TrimSpace(text) != "" {
			return validatePayload([]byte(text))
		}
	}
	record := make(map[string]any)
	for _, field := range legacyFields {
		value := data[field.column]
		if value == nil {
			continue
		}
		converted, err := legacyValue(value, field.kind)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", field.column, err)
		}
		record[field.wire] = converted
	}
	if len(record) == 0 {
		return nil, errors.New("empty payload without legacy fields")
	}
	encoded, err := json.Marshal(record)
	if err != nil {
		return nil, err
	}
	return validatePayload(encoded)
}

func legacyValue(value any, kind string) (any, error) {
	switch kind {
	case "bool", "int":
		number, ok := value.(int64)
		if !ok {
			return nil, errors.New("expected integer")
		}
		if kind == "bool" {
			return number != 0, nil
		}
		return number, nil
	case "number":
		switch value.(type) {
		case int64, float64:
			return value, nil
		}
		return nil, errors.New("expected number")
	}
	text, ok := value.(string)
	if !ok {
		return nil, errors.New("expected text")
	}
	switch kind {
	case "time":
		if text == "" {
			return time.Time{}, nil
		}
		return time.Parse(time.RFC3339Nano, text)
	case "object", "array":
		if strings.TrimSpace(text) == "" {
			return nil, nil
		}
		var decoded any
		if err := json.Unmarshal([]byte(text), &decoded); err != nil {
			return nil, err
		}
		if decoded == nil {
			return nil, nil
		}
		if kind == "object" {
			if _, ok := decoded.(map[string]any); !ok {
				return nil, errors.New("expected JSON object")
			}
		}
		if kind == "array" {
			if _, ok := decoded.([]any); !ok {
				return nil, errors.New("expected JSON array")
			}
		}
		return json.RawMessage(text), nil
	}
	return text, nil
}

func validatePayload(payload []byte) (map[string]any, error) {
	var record map[string]any
	decoder := json.NewDecoder(strings.NewReader(string(payload)))
	decoder.UseNumber()
	if err := decoder.Decode(&record); err != nil {
		return nil, err
	}
	if record == nil {
		return nil, errors.New("payload must be an object")
	}
	// Unmarshal also rejects trailing bytes that a single Decoder.Decode accepts.
	var check map[string]json.RawMessage
	if err := json.Unmarshal(payload, &check); err != nil {
		return nil, err
	}
	var schema string
	if data, ok := check["schema"]; ok {
		if err := json.Unmarshal(data, &schema); err != nil {
			return nil, err
		}
	}
	if schema != "" && schema != historySchema {
		return nil, fmt.Errorf("unsupported schema %q", schema)
	}
	var timestamp time.Time
	if data, ok := check["timestamp"]; ok {
		if err := json.Unmarshal(data, &timestamp); err != nil {
			return nil, err
		}
	}
	var typed Record
	if err := json.Unmarshal(payload, &typed); err != nil {
		return nil, fmt.Errorf("invalid record: %w", err)
	}
	return record, nil
}
