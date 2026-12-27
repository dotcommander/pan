package review

import (
	"encoding/json"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
)

const maxVerifyManifestBytes int64 = 1 << 20

// VerifyCmdForPath derives a repo-aware verification command for rel using
// bounded os.OpenRoot manifest checks and strict POSIX single-quote escaping.
// Empty string means no safe single-line verification command applies.
func VerifyCmdForPath(root, rel string) string {
	slash := strings.ReplaceAll(rel, `\`, "/")
	if !safeRelativeTargetPath(slash) || isGeneratedPath(strings.ToLower(slash)) {
		return ""
	}
	var scope *os.Root
	if root != "" {
		if opened, err := os.OpenRoot(root); err == nil {
			scope = opened
			defer func() { _ = scope.Close() }()
		}
	}
	if cmd := phpVerifyCmd(scope, slash); cmd != "" {
		return cmd
	}
	profile := repoVerifyProfile(scope)
	switch {
	case isEnvTemplatePath(slash):
		return translateVerifyCmd(scope, profile, "go test ./...")
	case slash == "go.mod" || slash == "go.sum":
		return "go list -m all"
	case strings.HasSuffix(strings.ToLower(slash), ".go"):
		return goVerifyCmd(scope, slash)
	case isShellScript(slash):
		return commandWithPath("bash -n ", slash)
	case isConfigExt(slash) && profile == "go":
		return goVerifyCmd(scope, slash)
	case strings.HasPrefix(slash, "docs/") || strings.EqualFold(path.Base(slash), "README.md"):
		return translateVerifyCmd(scope, profile, "go test ./...")
	case strings.HasPrefix(slash, "testdata/") || strings.Contains(slash, "/testdata/"):
		return "go test ./..."
	case strings.HasSuffix(strings.ToLower(slash), ".sql"):
		return commandWithPath(`psql "$TEST_DATABASE_URL" -v ON_ERROR_STOP=1 -f `, slash)
	case isJSSourcePath(slash):
		return jsVerifyCmd(scope, slash)
	case slash == "package.json" || slash == "package-lock.json":
		if manifestHasScript(scope, "package.json", "build") {
			if rootFileExists(scope, "bun.lock") || rootFileExists(scope, "bun.lockb") {
				return "bun run build"
			}
			return "npm run build"
		}
	}
	return ""
}

func phpVerifyCmd(scope *os.Root, rel string) string {
	if (rel == "composer.json" || rel == "composer.lock") && rootFileExists(scope, "composer.json") {
		return "composer validate --strict"
	}
	if strings.HasSuffix(strings.ToLower(rel), ".php") {
		return commandWithPath("php -l ", rel)
	}
	return ""
}

func goVerifyCmd(scope *os.Root, rel string) string {
	dir := nearestGoPkgDir(scope, rel)
	if dir == "." {
		return "go test ./..."
	}
	arg := shellQuote("./" + dir + "/...")
	if arg == "" {
		return ""
	}
	return "go test " + arg
}

func nearestGoPkgDir(scope *os.Root, rel string) string {
	dir := path.Dir(rel)
	if dir == "." || scope == nil {
		return dir
	}
	for {
		if dirHasGoFiles(scope, dir) {
			return dir
		}
		if dir == "." {
			return "."
		}
		dir = path.Dir(dir)
	}
}

func dirHasGoFiles(scope *os.Root, relDir string) bool {
	if scope == nil {
		return false
	}
	f, err := scope.Open(filepath.FromSlash(relDir))
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	entries, err := f.ReadDir(256)
	if err != nil && err != io.EOF {
		return false
	}
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".go") {
			return true
		}
	}
	return false
}

func jsVerifyCmd(scope *os.Root, rel string) string {
	if scope == nil {
		return ""
	}
	pkgDir, scripts := nearestPackageJSONScripts(scope, rel)
	if pkgDir == "" {
		return ""
	}
	script := ""
	for _, name := range []string{"typecheck", "check", "test", "build"} {
		if _, ok := scripts[name]; ok {
			script = name
			break
		}
	}
	if script == "" {
		return ""
	}
	useBun := rootFileExists(scope, joinRel(pkgDir, "bun.lock")) || rootFileExists(scope, joinRel(pkgDir, "bun.lockb"))
	if pkgDir == "." {
		if useBun {
			return "bun run " + shellQuote(script)
		}
		return "npm run " + shellQuote(script)
	}
	dirArg, scriptArg := shellPathArg(pkgDir), shellQuote(script)
	if dirArg == "" || scriptArg == "" {
		return ""
	}
	if useBun {
		return "bun --cwd " + dirArg + " run " + scriptArg
	}
	return "npm --prefix " + dirArg + " run " + scriptArg
}

func nearestPackageJSONScripts(scope *os.Root, rel string) (string, map[string]string) {
	dir := path.Dir(rel)
	for {
		data, ok := readRootManifest(scope, joinRel(dir, "package.json"))
		if ok {
			var pkg struct {
				Scripts map[string]string `json:"scripts"`
			}
			if json.Unmarshal(data, &pkg) == nil && len(pkg.Scripts) > 0 {
				return dir, pkg.Scripts
			}
		}
		if dir == "." {
			return "", nil
		}
		dir = path.Dir(dir)
	}
}

func repoVerifyProfile(scope *os.Root) string {
	switch {
	case rootFileExists(scope, "composer.json"):
		return "php"
	case rootFileExists(scope, "go.mod"):
		return "go"
	case rootFileExists(scope, "package.json"):
		return "node"
	default:
		return ""
	}
}

func translateVerifyCmd(scope *os.Root, profile, cmd string) string {
	switch profile {
	case "php":
		if cmd == "go test ./..." {
			if manifestHasScript(scope, "composer.json", "test") {
				return "composer test"
			}
			if rootFileExists(scope, "phpunit.xml") {
				return "vendor/bin/phpunit"
			}
			return "composer validate --strict"
		}
	case "node":
		if cmd == "go test ./..." {
			if manifestHasScript(scope, "package.json", "test") {
				if rootFileExists(scope, "bun.lock") || rootFileExists(scope, "bun.lockb") {
					return "bun run test"
				}
				return "npm test"
			}
			if manifestHasScript(scope, "package.json", "build") {
				return "npm run build"
			}
		}
	}
	return cmd
}

func rootFileExists(scope *os.Root, rel string) bool {
	if scope == nil {
		return false
	}
	info, err := scope.Lstat(filepath.FromSlash(rel))
	return err == nil && info.Mode().IsRegular()
}

func readRootManifest(scope *os.Root, rel string) ([]byte, bool) {
	if scope == nil {
		return nil, false
	}
	info, err := scope.Lstat(filepath.FromSlash(rel))
	if err != nil || !info.Mode().IsRegular() {
		return nil, false
	}
	f, err := scope.Open(filepath.FromSlash(rel))
	if err != nil {
		return nil, false
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, maxVerifyManifestBytes+1))
	if err != nil || int64(len(data)) > maxVerifyManifestBytes {
		return nil, false
	}
	return data, true
}

func manifestHasScript(scope *os.Root, rel, name string) bool {
	data, ok := readRootManifest(scope, rel)
	if !ok {
		return false
	}
	var parsed struct {
		Scripts map[string]any `json:"scripts"`
	}
	if json.Unmarshal(data, &parsed) != nil {
		return false
	}
	_, exists := parsed.Scripts[name]
	return exists
}

func joinRel(dir, name string) string {
	if dir == "." || dir == "" {
		return name
	}
	return dir + "/" + name
}

func isEnvTemplatePath(rel string) bool {
	name := strings.ToLower(path.Base(rel))
	return name == ".env" || strings.HasPrefix(name, ".env.") || strings.Contains(name, "env.example")
}

func isShellScript(rel string) bool {
	lower := strings.ToLower(rel)
	return strings.HasSuffix(lower, ".sh") || strings.HasPrefix(lower, "scripts/")
}

func isConfigExt(rel string) bool {
	switch strings.ToLower(path.Ext(rel)) {
	case ".yaml", ".yml", ".toml", ".json":
		return true
	default:
		return false
	}
}

func isJSSourcePath(rel string) bool {
	switch strings.ToLower(path.Ext(rel)) {
	case ".js", ".jsx", ".ts", ".tsx", ".mjs", ".cjs":
		return true
	default:
		return false
	}
}

func commandWithPath(prefix, value string) string {
	arg := shellPathArg(value)
	if arg == "" {
		return ""
	}
	return prefix + arg
}

func shellPathArg(value string) string {
	if strings.HasPrefix(value, "-") {
		value = "./" + value
	}
	return shellQuote(value)
}

func shellQuote(value string) string {
	if value == "" || strings.ContainsAny(value, "\r\n\x00") {
		return ""
	}
	if strings.IndexFunc(value, func(r rune) bool {
		return !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') ||
			(r >= '0' && r <= '9') || strings.ContainsRune("_@%+=:,./-", r))
	}) == -1 {
		return value
	}
	return "'" + strings.ReplaceAll(value, "'", "'\"'\"'") + "'"
}
