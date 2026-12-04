package retrieval

import (
	"bytes"
	"fmt"
	"slices"
	"strings"

	"github.com/dotcommander/pan/internal/analyze"
)

// EvalAnchor identifies the exact captured source line that explains a case.
type EvalAnchor struct {
	Path string `json:"path"`
	Line int    `json:"line"`
	Text string `json:"text"`
}

// EvalRanks gives one-based target ranks in the emitted top five. Nil means a miss.
type EvalRanks struct {
	FileRank *int `json:"file_rank"`
	LineRank *int `json:"line_rank"`
}

// EvalHits counts anchored cases and their respective packet hits.
type EvalHits struct {
	Cases    int `json:"cases"`
	FileHits int `json:"file_hits"`
	LineHits int `json:"line_hits"`
}

func (c EvalCase) validateAnchorLabels() error {
	for _, a := range c.ExpectedAnchors {
		if a.Path == "" || !slices.Contains(c.ExpectedPaths, a.Path) {
			return fmt.Errorf("case %s anchor %s:%d: path must be in expected_paths", c.ID, a.Path, a.Line)
		}
		if a.Line < 1 || strings.TrimSpace(a.Text) == "" || strings.ContainsAny(a.Text, "\r\n") {
			return fmt.Errorf("case %s anchor %s:%d: expected a positive line and single nonblank source line", c.ID, a.Path, a.Line)
		}
	}
	return nil
}

func (c EvalCase) validateAnchorSource(snap analyze.Snapshot) error {
	for _, a := range c.ExpectedAnchors {
		source, ok := snap.Source(a.Path)
		if !ok {
			return fmt.Errorf("case %s anchor %s:%d: missing captured source", c.ID, a.Path, a.Line)
		}
		var number int
		for line := range bytes.Lines(source) {
			number++
			if number == a.Line {
				// Match the ScanLines convention used by readSymbolSource.
				line = bytes.TrimSuffix(bytes.TrimSuffix(line, []byte("\n")), []byte("\r"))
				if string(line) != a.Text {
					return fmt.Errorf("case %s anchor %s:%d: text differs from captured source", c.ID, a.Path, a.Line)
				}
				break
			}
		}
		if number < a.Line {
			return fmt.Errorf("case %s anchor %s:%d: line beyond captured source", c.ID, a.Path, a.Line)
		}
	}
	return nil
}

func scoreTopFive(c EvalCase, targets []TaskTarget) *EvalRanks {
	if len(c.ExpectedAnchors) == 0 {
		return nil
	}
	ranks := &EvalRanks{}
	for i, target := range targets[:min(5, len(targets))] {
		if !slices.Contains(c.ExpectedPaths, target.Path) {
			continue
		}
		rank := i + 1
		if ranks.FileRank == nil {
			ranks.FileRank = &rank
		}
		for _, a := range c.ExpectedAnchors {
			if a.Path != target.Path {
				continue
			}
			for _, source := range target.Source {
				if slices.Contains(source.Lines, SourceLine{Number: a.Line, Text: a.Text}) {
					ranks.LineRank = &rank
					return ranks
				}
			}
		}
	}
	return ranks
}

func (a *EvalAggregate) countTopFive(result EvalResult) {
	if result.TopFive == nil {
		return
	}
	if a.TopFiveByClass == nil {
		a.TopFiveByClass = make(map[string]EvalHits)
	}
	hits := a.TopFiveByClass[result.Classification]
	hits.Cases++
	if result.TopFive.FileRank != nil {
		hits.FileHits++
	}
	if result.TopFive.LineRank != nil {
		hits.LineHits++
	}
	a.TopFiveByClass[result.Classification] = hits
}
