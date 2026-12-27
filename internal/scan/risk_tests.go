package scan

import (
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/dotcommander/pan/internal/analyze"
	"github.com/dotcommander/pan/internal/fileclass"
)

const (
	testGapMinLines      = 80
	weakOracleMinCases   = 3
	weakOracleLargeLines = 200
	weakOracleMinAsserts = 3
)

var (
	reTestSleep      = regexp.MustCompile(`\btime\.Sleep\s*\(`)
	reTestNondet     = regexp.MustCompile(`\b(?:rand\.(?:Intn|IntN|Int|Int31|Int32|Int32N|Int63|Int64|Int64N|Uint|Uint32|Uint64|UintN|Float32|Float64|NormFloat64|ExpFloat64|Perm|Shuffle)\s*\(|rand\.(?:NewSource|Seed)\s*\([^)\n]*time\.Now|http\.(?:Get|Post|Head)\s*\()`)
	reTestCaseBlock  = regexp.MustCompile(`\bfunc\s+Test\w+|\.Run\s*\(`)
	reTestAssertion  = regexp.MustCompile(`\b(?:t\.(?:Fatal|Fatalf|Error|Errorf|Fail|FailNow)|assert\.|require\.|if\s+.*(?:!=|==))`)
	reRustInlineTest = regexp.MustCompile(`#\[\s*cfg\s*\(\s*test\s*\)\s*\]`)
)

func snapshotFileSet(snap analyze.Snapshot) (map[string]bool, map[string]bool) {
	files := make(map[string]bool, len(snap.Files))
	goTestDirs := make(map[string]bool)
	for _, file := range snap.Files {
		clean := path.Clean(file.Path)
		files[clean] = true
		if strings.HasSuffix(clean, "_test.go") {
			goTestDirs[path.Dir(clean)] = true
		}
	}
	return files, goTestDirs
}

func isArchitectureExt(rel string) bool {
	switch strings.ToLower(filepath.Ext(rel)) {
	case ".go", ".ts", ".tsx", ".js", ".jsx", ".py", ".php", ".rb", ".java", ".rs":
		return true
	default:
		return false
	}
}

func hasNearbyTest(rel string, text string, files map[string]bool, goTestDirs map[string]bool) bool {
	clean := path.Clean(rel)
	dir := path.Dir(clean)
	ext := strings.ToLower(path.Ext(clean))
	stem := strings.TrimSuffix(path.Base(clean), path.Ext(clean))
	join := func(name string) string {
		if dir == "." {
			return name
		}
		return dir + "/" + name
	}
	switch ext {
	case ".go":
		return files[join(stem+"_test.go")] || goTestDirs[dir]
	case ".py":
		return files[join("test_"+stem+".py")] || files[join(stem+"_test.py")]
	case ".ts", ".tsx", ".js", ".jsx":
		return files[join(stem+".test"+ext)] || files[join(stem+".spec"+ext)]
	case ".rs":
		return reRustInlineTest.MatchString(text) || files[join(stem+"_test.rs")] || files["tests/"+stem+".rs"]
	case ".java":
		return files[join(stem+"Test.java")]
	case ".php":
		return files[join(stem+"Test.php")]
	case ".rb":
		return files[join(stem+"_test.rb")] || files[join(stem+"_spec.rb")]
	default:
		return true
	}
}

func addProductionTestGap(rel string, lines []sourceLine, class fileclass.Class, docOnly bool, table riskTable, risk *FileRisk, add func(int, string, string)) {
	if table.files == nil || docOnly || len(lines) < testGapMinLines {
		return
	}
	if class != fileclass.Production || isTestPath(rel) || !isArchitectureExt(rel) {
		return
	}
	text := linesText(lines)
	if hasNearbyTest(rel, text, table.files, table.goTestDirs) {
		return
	}
	add(6, laneTestRisk, "test_gap:no nearby test")
	for i := range risk.ScoreComponents {
		if risk.ScoreComponents[i].Reason == "test_gap:no nearby test" {
			risk.ScoreComponents[i].EvidenceKind = "test-gap"
			break
		}
	}
}

func addTestQualityRisk(lines []sourceLine, risk *FileRisk, add func(int, string, string)) {
	text := linesText(lines)
	if !strings.Contains(text, "testing/synctest") {
		for _, m := range reTestSleep.FindAllStringIndex(text, 3) {
			recordArtifactFinding(risk, add, text, m[0], 6, laneTestRisk, "flake:fixed_wait")
		}
	}
	for _, m := range reTestNondet.FindAllStringIndex(text, 3) {
		recordArtifactFinding(risk, add, text, m[0], 4, laneTestRisk, "flake:nondeterministic_or_io")
	}
	cases := len(reTestCaseBlock.FindAllStringIndex(text, -1))
	assertions := len(reTestAssertion.FindAllStringIndex(text, -1))
	switch {
	case cases >= weakOracleMinCases && assertions == 0:
		recordArtifactFinding(risk, add, text, 0, 8, laneTestRisk, "oracle:no_assertions")
	case len(lines) >= weakOracleLargeLines && assertions < weakOracleMinAsserts:
		recordArtifactFinding(risk, add, text, 0, 6, laneTestRisk, "oracle:large_weak_test")
	}
}
