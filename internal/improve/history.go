package improve

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dotcommander/pan/internal/atomicfile"
)

// HistorySchema stamps every local improve history record.
const HistorySchema = "pan.improve-history/v1"

const modelField = "model"

// Record is one append-only local history entry for a guarded improve run.
// Only refactor and prep workflows append records; read-only commands never
// write history.
type Record struct {
	StrategyID         string           `json:"strategy_id,omitempty"`
	Branch             string           `json:"branch,omitempty"`
	Provider           string           `json:"provider,omitempty"`
	Model              string           `json:"model,omitempty"`
	FeeEarned          float64          `json:"fee_earned,omitempty"`
	NetSymbolReduction int              `json:"net_symbol_reduction,omitempty"`
	SymbolsAdded       int              `json:"symbols_added,omitempty"`
	SymbolsModified    int              `json:"symbols_modified,omitempty"`
	StructuralMetrics  bool             `json:"structural_metrics,omitempty"`
	Prep               *PrepContext     `json:"prep,omitempty"`
	Refactor           *RefactorContext `json:"refactor_context,omitempty"`
	Target             *TargetContext   `json:"target_context,omitempty"`
	Candidates         *CandidatePacket `json:"candidate_packet,omitempty"`
	Schema             string           `json:"schema"`
	Timestamp          time.Time        `json:"timestamp"`
	RunType            string           `json:"run_type"`
	RepoPath           string           `json:"repo_path"`
	RepoHead           string           `json:"repo_head,omitempty"`
	Success            bool             `json:"success"`
	Outcome            string           `json:"outcome"`
	Reason             string           `json:"reason,omitempty"`
	DryRun             bool             `json:"dry_run"`
	LinesAdded         int              `json:"lines_added,omitempty"`
	LinesDeleted       int              `json:"lines_deleted,omitempty"`
	NetReduction       int              `json:"net_line_reduction,omitempty"`
	SymbolsDeleted     int              `json:"symbols_deleted,omitempty"`
	ChangedFiles       []string         `json:"changed_files,omitempty"`
	BaselineCoverage   float64          `json:"baseline_coverage,omitempty"`
	FinalCoverage      float64          `json:"final_coverage,omitempty"`
	AlreadySufficient  bool             `json:"already_sufficient,omitempty"`
}

// History is an append-only JSONL ledger. Loads never write or repair files.
type History struct{ path string }

func NewHistory(path string) *History    { return &History{path: path} }
func HistoryPath(stateDir string) string { return filepath.Join(stateDir, "history.jsonl") }
func (h *History) Path() string          { return h.path }

// Append writes and syncs one schema-stamped record.
func (h *History) Append(rec Record) error {
	rec.Schema = HistorySchema
	if rec.Timestamp.IsZero() {
		rec.Timestamp = time.Now().UTC()
	}
	if err := h.establishJSONLAuthority(); err != nil {
		return err
	}
	line, err := json.Marshal(rec)
	if err != nil {
		return fmt.Errorf("encode history record: %w", err)
	}
	if mkdirErr := os.MkdirAll(filepath.Dir(h.path), 0o750); mkdirErr != nil {
		return fmt.Errorf("create history directory: %w", mkdirErr)
	}
	f, err := os.OpenFile(h.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("open history: %w", err)
	}
	defer func() { _ = f.Close() }()
	if lockErr := atomicfile.LockExclusive(f); lockErr != nil {
		return fmt.Errorf("lock history: %w", lockErr)
	}
	defer func() { _ = atomicfile.Unlock(f) }()
	if _, writeErr := f.Write(append(line, '\n')); writeErr != nil {
		return fmt.Errorf("write history: %w", writeErr)
	}
	if syncErr := f.Sync(); syncErr != nil {
		return fmt.Errorf("sync history: %w", syncErr)
	}
	return nil
}

// establishJSONLAuthority prevents an append from shadowing a legacy ledger.
func (h *History) establishJSONLAuthority() error {
	if _, err := os.Stat(h.path); err == nil {
		return nil
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("stat history: %w", err)
	}
	legacyPath := historyDBPath(h.path)
	if _, err := os.Stat(legacyPath); err == nil {
		return fmt.Errorf("legacy SQLite history requires import: pan-history-import --sqlite %q --jsonl %q", legacyPath, h.path)
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("stat legacy history: %w", err)
	}
	return nil
}

// Load returns every record in append order, including schema-less legacy JSONL.
func (h *History) Load() ([]Record, error) {
	if err := h.establishJSONLAuthority(); err != nil {
		return nil, err
	}
	f, err := os.Open(h.path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read history: %w", err)
	}
	defer f.Close()
	var records []Record
	reader := bufio.NewReader(f)
	for lineNumber := 1; ; lineNumber++ {
		// Decode one line as a stream, so record size does not impose an arbitrary
		// limit and loading does not retain a second copy of the entire ledger.
		line := &historyLineReader{reader: reader}
		decoder := json.NewDecoder(line)
		var rec Record
		err := decoder.Decode(&rec)
		if err == io.EOF {
			if line.eof {
				break
			}
			continue
		}
		if err != nil {
			if line.eof && !line.terminated && isTruncatedHistoryJSON(err) {
				break
			}
			return nil, fmt.Errorf("parse history line %d: %w", lineNumber, err)
		}
		var extra any
		if err := decoder.Decode(&extra); err != io.EOF {
			return nil, fmt.Errorf("parse history line %d: multiple values or invalid trailing data", lineNumber)
		}
		if rec.Schema != "" && rec.Schema != HistorySchema {
			return nil, fmt.Errorf("parse history line %d: unsupported schema %q", lineNumber, rec.Schema)
		}
		records = append(records, rec)
		if line.eof {
			break
		}
	}
	return records, nil
}

func isTruncatedHistoryJSON(err error) bool {
	return errors.Is(err, io.ErrUnexpectedEOF) || strings.Contains(err.Error(), "unexpected end of JSON input")
}

// historyLineReader exposes exactly one JSONL line without buffering it whole.
type historyLineReader struct {
	reader     *bufio.Reader
	done       bool
	eof        bool
	terminated bool
}

func (r *historyLineReader) Read(p []byte) (int, error) {
	if r.done {
		return 0, io.EOF
	}
	n := 0
	for n < len(p) {
		b, err := r.reader.ReadByte()
		if err != nil {
			r.done = true
			r.eof = err == io.EOF
			return n, err
		}
		p[n] = b
		n++
		if b == '\n' {
			r.done = true
			r.terminated = true
			break
		}
	}
	return n, nil
}

func historyDBPath(jsonlPath string) string {
	return strings.TrimSuffix(jsonlPath, ".jsonl") + ".sqlite"
}

// RecordsForRepo filters records to one repository, matching by absolute
// path so relative and absolute spellings of the same target agree.
func RecordsForRepo(records []Record, repoPath string) []Record {
	abs, absErr := filepath.Abs(repoPath)
	relevant := make([]Record, 0, len(records))
	for _, rec := range records {
		if absErr == nil {
			if recAbs, err := filepath.Abs(rec.RepoPath); err == nil && recAbs == abs {
				relevant = append(relevant, rec)
				continue
			}
		}
		if rec.RepoPath == repoPath {
			relevant = append(relevant, rec)
		}
	}
	return relevant
}
