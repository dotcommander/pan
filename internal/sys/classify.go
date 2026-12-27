package sys

import (
	"encoding/binary"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"slices"
	"strings"
)

// --- Build Provenance (formerly internal/buildinfo) ---

type BuildInfo struct {
	GoVersion     string `json:"go_version"`
	ModulePath    string `json:"module_path"`
	ModuleVersion string `json:"module_version"`
	VCSRevision   string `json:"vcs_revision"`
	VCSTime       string `json:"vcs_time"`
	VCSModified   bool   `json:"vcs_modified"`
}

func ReadBuildInfo() BuildInfo {
	var info BuildInfo
	bi, ok := debug.ReadBuildInfo()
	if !ok {
		return info
	}
	info.GoVersion, info.ModulePath, info.ModuleVersion = bi.GoVersion, bi.Main.Path, bi.Main.Version
	for _, s := range bi.Settings {
		switch s.Key {
		case "vcs.revision":
			info.VCSRevision = s.Value
		case "vcs.time":
			info.VCSTime = s.Value
		case "vcs.modified":
			info.VCSModified = s.Value == "true"
		}
	}
	return info
}

// --- Executable Header Detection (formerly internal/executable) ---

type ExecHeader uint8

const (
	ExecUnknown ExecHeader = iota
	ExecELF
	ExecMachO
	ExecFat32BE
	ExecFat32LE
	ExecFat64BE
	ExecFat64LE
	ExecMZ
)

func RecognizeExecutable(data []byte) ExecHeader {
	if len(data) < 4 {
		return ExecUnknown
	}
	switch binary.BigEndian.Uint32(data[:4]) {
	case 0x7f454c46:
		return ExecELF
	case 0xfeedface, 0xfeedfacf, 0xcefaedfe, 0xcffaedfe:
		return ExecMachO
	case 0xcafebabe:
		return ExecFat32BE
	case 0xbebafeca:
		return ExecFat32LE
	case 0xcafebabf:
		return ExecFat64BE
	case 0xbfbafeca:
		return ExecFat64LE
	}
	if data[0] == 'M' && data[1] == 'Z' {
		return ExecMZ
	}
	return ExecUnknown
}

// --- HTTP Route Vocabulary (formerly internal/routefact) ---

var (
	netHTTPNames = [...]string{"HandleFunc", "Handle"}
	httpVerbs    = [...]string{"Get", "Post", "Put", "Delete", "Patch", "Head", "Options", "Connect", "Trace"}
)

func IsNetHTTPRegistration(name string) bool { return slices.Contains(netHTTPNames[:], name) }
func NetHTTPPattern() string                 { return strings.Join(netHTTPNames[:], "|") }
func VerbPattern() string                    { return strings.Join(httpVerbs[:], "|") }

func HTTPVerb(name string) string {
	if slices.Contains(httpVerbs[:], name) {
		return strings.ToUpper(name)
	}
	return ""
}

func IsHTTPMethod(name string) bool {
	for _, v := range httpVerbs {
		if strings.ToUpper(v) == name {
			return true
		}
	}
	return false
}

// --- Single File-Role Classifier (replaces fileclass + duplicate scan/cull checks) ---

type FileClass string

const (
	ClassGenerated  FileClass = "generated"
	ClassVendor     FileClass = "vendor"
	ClassTest       FileClass = "test"
	ClassFixture    FileClass = "fixture"
	ClassDocs       FileClass = "docs"
	ClassExample    FileClass = "example"
	ClassData       FileClass = "receipt/data"
	ClassProduction FileClass = "production"
	ClassUnknown    FileClass = "unknown"
)

var validClasses = []string{
	string(ClassGenerated), string(ClassVendor), string(ClassTest), string(ClassFixture),
	string(ClassDocs), string(ClassExample), string(ClassData), string(ClassProduction),
	string(ClassUnknown), "all",
}

func ValidFileClass(value string) bool { return slices.Contains(validClasses, value) }

func ClassifyFile(filePath, language string, generated bool) FileClass {
	if generated {
		return ClassGenerated
	}
	clean := strings.TrimPrefix(filepath.ToSlash(filepath.Clean(strings.ReplaceAll(filePath, `\`, "/"))), "./")
	lower := strings.ToLower(clean)
	segments := strings.Split(lower, "/")
	base := segments[len(segments)-1]

	if slices.Contains(segments, "generated") || strings.Contains(lower, ".gen.") || strings.Contains(lower, ".generated.") ||
		strings.HasSuffix(base, ".pb.go") || strings.HasSuffix(base, ".min.js") || strings.HasSuffix(base, ".bundle.js") {
		return ClassGenerated
	}
	if slices.Contains(segments, "vendor") || slices.Contains(segments, "node_modules") || slices.Contains(segments, "third_party") {
		return ClassVendor
	}
	if IsTestFilename(base) || slices.Contains(segments, "test") || slices.Contains(segments, "tests") || slices.Contains(segments, "__tests__") {
		return ClassTest
	}
	if slices.Contains(segments, "testdata") || slices.Contains(segments, "fixtures") || slices.Contains(segments, "fixture") {
		return ClassFixture
	}
	if slices.Contains(segments, "docs") || slices.Contains(segments, "doc") ||
		base == "readme.md" || base == "contributing.md" || base == "changelog.md" || base == "license.md" {
		return ClassDocs
	}
	if slices.Contains(segments, "example") || slices.Contains(segments, "examples") || strings.HasPrefix(base, "example_") {
		return ClassExample
	}
	if slices.Contains(segments, ".work") || slices.Contains(segments, "receipts") || slices.Contains(segments, "artifacts") ||
		slices.Contains(segments, "benchmarks") || strings.HasSuffix(base, ".jsonl") {
		return ClassData
	}
	if language != "" && language != "unknown" && language != "markdown" {
		return ClassProduction
	}
	return ClassUnknown
}

func IsTestFilename(base string) bool {
	if strings.HasSuffix(base, "_test.go") || strings.HasSuffix(base, "_test.py") || (strings.HasPrefix(base, "test_") && strings.HasSuffix(base, ".py")) {
		return true
	}
	for _, s := range []string{".test.ts", ".test.tsx", ".test.js", ".test.jsx", ".spec.ts", ".spec.tsx", ".spec.js", ".spec.jsx", ".test.mjs", ".spec.mjs", ".test.cjs", ".spec.cjs"} {
		if strings.HasSuffix(base, s) {
			return true
		}
	}
	return false
}

func IsArtifactPath(filePath string) bool {
	clean := strings.TrimPrefix(filepath.ToSlash(filepath.Clean(strings.ReplaceAll(filePath, `\`, "/"))), "./")
	lower := strings.ToLower(clean)
	base := filepath.Base(lower)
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
	switch filepath.Ext(base) {
	case ".tf", ".tfvars", ".sql", ".yaml", ".yml":
		return true
	case ".json":
		return strings.Contains(base, "openapi") || strings.Contains(base, "swagger")
	}
	return false
}

// --- Single Environment & Output Secret Scrubber ---

var secretRedactionRules = []struct {
	re   *regexp.Regexp
	repl string
}{
	{regexp.MustCompile(`(?i)\b([a-z][a-z0-9+.-]*://)[^/?#@\s]+@`), `${1}`},
	{regexp.MustCompile(`(?i)(\bBearer[ \t]+)[A-Za-z0-9._~+/=-]{12,}(["',;)\]}]|$)`), `${1}[redacted]${2}`},
	{regexp.MustCompile(`\beyJ[A-Za-z0-9_-]+\.eyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]{4,}\b`), `[redacted]`},
	{regexp.MustCompile(`\bwhsig_[A-Za-z0-9._~+/=-]{12,}`), `[redacted]`},
	{regexp.MustCompile(`\b(?:ghp|gho|ghu|ghs|ghr)_[A-Za-z0-9_]{36,}\b|\bgithub_pat_[A-Za-z0-9_]{20,}_[A-Za-z0-9_]{20,}\b|\bsk-[A-Za-z0-9]{20,}\b|\bxox[baprs]-[A-Za-z0-9-]{20,}\b|\bAKIA[0-9A-Z]{16}\b`), `[redacted]`},
	{regexp.MustCompile(`(?i)(\b(?:authorization|proxy-authorization|api[_-]?key|access[_-]?token|auth[_-]?token|token|secret|password|passwd|credential)\b["']?[ \t]*(?::|=)[ \t]*["']?)([A-Za-z0-9][A-Za-z0-9._~+/=-]{7,})`), `${1}[redacted]`},
}

func ScrubSecrets(text string) string {
	for _, r := range secretRedactionRules {
		text = r.re.ReplaceAllString(text, r.repl)
	}
	return text
}

func ScrubEnv(env []string, extraKeys ...string) []string {
	extra := make(map[string]bool, len(extraKeys))
	for _, k := range extraKeys {
		if k != "" {
			extra[strings.ToUpper(k)] = true
		}
	}
	out := make([]string, 0, len(env))
	for _, entry := range env {
		key, _, ok := strings.Cut(entry, "=")
		if !ok {
			continue
		}
		upper := strings.ToUpper(key)
		if extra[upper] || isSensitiveEnvKey(upper) {
			continue
		}
		out = append(out, entry)
	}
	return out
}

func isSensitiveEnvKey(upper string) bool {
	for _, p := range []string{"AWS_", "PAN_", "OPENAI_", "ANTHROPIC_", "GEMINI_"} {
		if strings.HasPrefix(upper, p) {
			return true
		}
	}
	for _, s := range []string{"_API_KEY", "_TOKEN", "_SECRET", "_PASSWORD", "_AUTH_HEADER", "_PRIVATE_KEY"} {
		if strings.HasSuffix(upper, s) {
			return true
		}
	}
	return upper == "GOOGLE_API_KEY" || upper == "GITHUB_TOKEN" || upper == "GH_TOKEN"
}
