// Package fileclass derives deterministic repository-file roles without
// changing the persisted analysis snapshot schema.
package fileclass

import (
	"path/filepath"
	"slices"
	"strings"
)

var validClasses = []string{string(Generated), string(Vendor), string(Test), string(Fixture), string(Docs), string(Example), string(Data), string(Production), string(Unknown), "all"}

// Valid reports whether value is an accepted CLI class selector.
func Valid(value string) bool { return slices.Contains(validClasses, value) }

// Class describes the role a file plays in a repository.
type Class string

const (
	Generated  Class = "generated"
	Vendor     Class = "vendor"
	Test       Class = "test"
	Fixture    Class = "fixture"
	Docs       Class = "docs"
	Example    Class = "example"
	Data       Class = "receipt/data"
	Production Class = "production"
	Unknown    Class = "unknown"
)

// Classify returns a precedence-ordered role derived from repository-relative
// identity facts. Paths are normalized to slash form before matching.
func Classify(filePath, language string, generated bool) Class {
	if generated {
		return Generated
	}
	portable := strings.ReplaceAll(filePath, `\`, "/")
	clean := strings.TrimPrefix(filepath.ToSlash(filepath.Clean(portable)), "./")
	lower := strings.ToLower(clean)
	segments := strings.Split(lower, "/")
	if hasSegment(segments, "generated") {
		return Generated
	}
	if hasSegment(segments, "vendor") || hasSegment(segments, "node_modules") || hasSegment(segments, "third_party") {
		return Vendor
	}
	base := segments[len(segments)-1]
	if isTestFilename(base) || hasSegment(segments, "test") || hasSegment(segments, "tests") {
		return Test
	}
	if hasSegment(segments, "testdata") || hasSegment(segments, "fixtures") || hasSegment(segments, "fixture") {
		return Fixture
	}
	if hasSegment(segments, "docs") || base == "readme.md" || base == "contributing.md" || base == "changelog.md" || base == "license.md" {
		return Docs
	}
	if hasSegment(segments, "example") || hasSegment(segments, "examples") || strings.HasPrefix(base, "example_") {
		return Example
	}
	if hasSegment(segments, ".work") || hasSegment(segments, "receipts") || hasSegment(segments, "artifacts") || hasSegment(segments, "benchmarks") || strings.HasSuffix(base, ".jsonl") {
		return Data
	}
	if language != "" && language != "unknown" && language != "markdown" {
		return Production
	}
	return Unknown
}

func hasSegment(segments []string, want string) bool {
	for _, segment := range segments {
		if segment == want {
			return true
		}
	}
	return false
}

func isTestFilename(base string) bool {
	if strings.HasSuffix(base, "_test.go") || strings.HasSuffix(base, "_test.py") || strings.HasPrefix(base, "test_") && strings.HasSuffix(base, ".py") {
		return true
	}
	for _, suffix := range []string{".test.ts", ".test.tsx", ".test.js", ".test.jsx", ".spec.ts", ".spec.tsx", ".spec.js", ".spec.jsx"} {
		if strings.HasSuffix(base, suffix) {
			return true
		}
	}
	return false
}

// IsArtifact reports whether filePath names an infrastructure, workflow,
// container, migration, OpenAPI contract, or dependency manifest surface
// inspected by multi-surface risk detectors.
func IsArtifact(filePath string) bool {
	portable := strings.ReplaceAll(filePath, `\`, "/")
	clean := strings.TrimPrefix(filepath.ToSlash(filepath.Clean(portable)), "./")
	lower := strings.ToLower(clean)
	base := lower
	if i := strings.LastIndexByte(lower, '/'); i >= 0 {
		base = lower[i+1:]
	}
	if strings.HasPrefix(lower, ".github/workflows/") && (strings.HasSuffix(lower, ".yml") || strings.HasSuffix(lower, ".yaml")) {
		return true
	}
	if base == "dockerfile" || base == "containerfile" || strings.HasPrefix(base, "dockerfile.") || strings.HasSuffix(base, ".dockerfile") {
		return true
	}
	switch base {
	case "go.mod", "package.json", "composer.json", "pyproject.toml", "requirements.txt", "requirements.in":
		return true
	}
	switch strings.ToLower(filepath.Ext(base)) {
	case ".tf", ".tfvars", ".sql", ".yaml", ".yml":
		return true
	case ".json":
		return strings.Contains(base, "openapi") || strings.Contains(base, "swagger")
	}
	return false
}
