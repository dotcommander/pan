// Package htmlmap renders a self-contained, offline browser for a selected Pan map.
package htmlmap

import (
	"bytes"
	"embed"
	"encoding/json"
	"fmt"
	"html/template"
	"strings"

	"github.com/dotcommander/pan/internal/codemap"
	"github.com/dotcommander/pan/internal/render"
)

//go:embed templates/*
var assets embed.FS

type artifact struct {
	ArtifactSchemaVersion int                      `json:"artifact_schema_version"`
	Kind                  string                   `json:"kind"`
	Map                   codemap.StructuredOutput `json:"map"`
	Graph                 graph                    `json:"graph"`
}

type graph struct {
	SchemaVersion      int           `json:"schema_version"`
	Relation           string        `json:"relation"`
	Resolver           string        `json:"resolver"`
	SupportedLanguages []string      `json:"supported_languages"`
	Scope              string        `json:"scope"`
	Nodes              []graphNode   `json:"nodes"`
	Edges              []graphEdge   `json:"edges"`
	OmittedTargets     []omitted     `json:"omitted_targets"`
	UnsupportedFiles   []unsupported `json:"unsupported_files"`
}

type graphNode struct {
	ID           string   `json:"id"`
	Directory    string   `json:"directory"`
	Language     string   `json:"language"`
	PackageNames []string `json:"package_names"`
	FilePaths    []string `json:"file_paths"`
}

type graphEdge struct {
	From          string   `json:"from"`
	To            string   `json:"to"`
	EvidenceFiles []string `json:"evidence_files"`
}

type omitted struct {
	From            string   `json:"from"`
	TargetDirectory string   `json:"target_directory"`
	EvidenceFiles   []string `json:"evidence_files"`
	Reason          string   `json:"reason"`
}

type unsupported struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

type page struct {
	Repository   string
	Complete     bool
	Selection    codemap.OutputSelection
	Coverage     codemap.ParseCoverage
	Budget       int
	Limits       []string
	Skipped      []string
	SkippedCount int
	Diagnostics  int
	Omitted      int
	Unsupported  int
	Data         template.JS
	CSS          template.CSS
	GraphJS      template.JS
	BrowserJS    template.JS
}

// Render serializes the envelope without scanning the repository or loading external resources.
// Equal envelope inputs produce byte-identical documents.
func Render(envelope render.Envelope) ([]byte, error) {
	var serialized bytes.Buffer
	if err := render.Write(&serialized, "json", envelope); err != nil {
		return nil, fmt.Errorf("serialize map envelope: %w", err)
	}
	var payload struct {
		Result artifact `json:"result"`
	}
	if err := json.Unmarshal(serialized.Bytes(), &payload); err != nil {
		return nil, fmt.Errorf("decode map artifact: %w", err)
	}
	if payload.Result.ArtifactSchemaVersion != 1 || payload.Result.Kind != "html-map" ||
		payload.Result.Map.SchemaVersion != 2 || payload.Result.Graph.SchemaVersion != 1 {
		return nil, fmt.Errorf("unsupported HTML map artifact schema")
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, serialized.Bytes()); err != nil {
		return nil, fmt.Errorf("compact map envelope: %w", err)
	}
	// The JSON encoder already escapes HTML metacharacters; this additionally
	// prevents a literal script end tag if the serialization policy changes.
	safeJSON := strings.ReplaceAll(compact.String(), "</", `<\/`)
	css, err := assets.ReadFile("templates/map.css")
	if err != nil {
		return nil, err
	}
	graphJS, err := assets.ReadFile("templates/graph.js")
	if err != nil {
		return nil, err
	}
	browserJS, err := assets.ReadFile("templates/browser.js")
	if err != nil {
		return nil, err
	}
	tmpl, err := template.ParseFS(assets, "templates/page.html")
	if err != nil {
		return nil, fmt.Errorf("parse HTML map template: %w", err)
	}
	view := page{
		Repository: envelope.Repository, Complete: envelope.Analysis.Complete,
		Selection: payload.Result.Map.Selection, Coverage: payload.Result.Map.Coverage,
		Budget: payload.Result.Map.Config.MaxTokens, Limits: envelope.Analysis.Limits,
		Skipped: envelope.Analysis.Skipped, SkippedCount: envelope.Analysis.SkippedCount,
		Diagnostics: len(envelope.Diagnostics), Omitted: len(payload.Result.Graph.OmittedTargets),
		Unsupported: len(payload.Result.Graph.UnsupportedFiles),
		Data:        template.JS(safeJSON), CSS: template.CSS(css),
		GraphJS: template.JS(graphJS), BrowserJS: template.JS(browserJS),
	}
	var output bytes.Buffer
	if err := tmpl.Execute(&output, view); err != nil {
		return nil, fmt.Errorf("render HTML map: %w", err)
	}
	return output.Bytes(), nil
}
