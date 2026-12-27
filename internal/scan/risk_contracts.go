package scan

import (
	"encoding/json"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/dotcommander/pan/internal/analyze"
)

var (
	reSQLDestructive   = regexp.MustCompile(`(?is)\b(?:DROP\s+TABLE|DROP\s+COLUMN|TRUNCATE(?:\s+TABLE)?|ALTER\s+TABLE\b.{0,160}\bDROP\b)`)
	reSQLRollbackCue   = regexp.MustCompile(`(?i)\b(?:down|rollback|revert|undo|def\s+down|down\(\s*\))\b`)
	reSQLDeleteStmt    = regexp.MustCompile(`(?is)\bDELETE\s+FROM\s+\S+[^;]{0,240};?`)
	reSQLUpdateStmt    = regexp.MustCompile(`(?is)\bUPDATE\s+\S+\s+SET\b[^;]{0,240};?`)
	reSQLCreateIndex   = regexp.MustCompile(`(?is)\bCREATE\s+(?:UNIQUE\s+)?INDEX\s+[^;]{0,240};?`)
	reOpenAPIMarker    = regexp.MustCompile(`(?mi)^\s*openapi\s*:\s*['"]?\d|"\s*openapi\s*"\s*:\s*"\d`)
	reOpenAPIOps       = regexp.MustCompile(`(?mi)^\s*(?:get|put|post|delete|options|head|patch|trace):\s*$|"(?:get|put|post|delete|options|head|patch|trace)"\s*:`)
	reOpenAPISec       = regexp.MustCompile(`(?m)^\s*security:\s*|"\s*security\s*"\s*:`)
	reOpenAPISchemes   = regexp.MustCompile(`\b(?:securitySchemes|securityDefinitions)\b`)
	reOpenAPIAnonSec   = regexp.MustCompile(`(?m)^\s*security:\s*\[\s*\]\s*$|^\s*-\s*\{\s*\}\s*$|"security"\s*:\s*\[\s*(?:\{\s*\})?\s*\]`)
	reOpenAPIServerURL = regexp.MustCompile(`(?mi)(?:url:\s*["']?|"url"\s*:\s*")http://([^"'\s]+)`)
	reOpenAPIBasic     = regexp.MustCompile(`(?is)\btype:\s*http\b.{0,120}\bscheme:\s*basic\b|"type"\s*:\s*"http".{0,160}"scheme"\s*:\s*"basic"`)
	reOpenAPIImplicit  = regexp.MustCompile(`(?m)^\s*implicit:\s*$|"implicit"\s*:`)
	reCORSWildOrigin   = regexp.MustCompile(`(?i)access-control-allow-origin['"]?\s*[:=,]\s*['"]?\*|alloworigin\s*\(\s*['"]\*['"]|origin\s*:\s*['"]\*['"]`)
	reCORSAllowCreds   = regexp.MustCompile(`(?i)access-control-allow-credentials['"]?\s*[:=,]\s*['"]?true\b|allowcredentials\s*\(\s*true\s*\)|credentials\s*:\s*true`)
	reCORSReflected    = regexp.MustCompile(`(?is)(?:access-control-allow-origin|alloworigin|origin\s*:).{0,160}(?:request\.headers?\[['"]origin['"]\]|req\.headers?\.origin|r\.Header\.Get\(['"]Origin['"]\)|request\.headers\.get\(['"]origin['"]\)|\$?_SERVER\[['"]HTTP_ORIGIN['"]\])`)
	reCORSVaryOrigin   = regexp.MustCompile(`(?i)\bvary\b.{0,80}\borigin\b|origin.{0,80}\bvary\b`)
	reCookieSet        = regexp.MustCompile(`(?i)(?:set-cookie|http\.SetCookie|\.setcookie\s*\(|\bsetcookie\s*\(|\bres\.cookie\s*\(|response\.set_cookie\s*\(|cookies\.set\s*\()`)
	reCookieSensitive  = regexp.MustCompile(`(?i)(?:session|sess|auth|token|jwt|csrf|xsrf)`)
	reCookieHttpOnly   = regexp.MustCompile(`(?i)\bhttponly\b\s*[:=]?\s*(?:true|1)?`)
	reCookieSecure     = regexp.MustCompile(`(?i)\bsecure\b\s*[:=]?\s*(?:true|1)?`)
	reCookieSecureOff  = regexp.MustCompile(`(?i)\bsecure\b\s*[:=]\s*(?:false|0)`)
	reCookieSameSite   = regexp.MustCompile(`(?i)samesite|same_site|same-site`)
	reCookieSSNone     = regexp.MustCompile(`(?i)samesite\s*[:=]\s*['"]?none\b`)
	reCookieSecureTrue = regexp.MustCompile(`(?i)\bsecure\b\s*[:=]?\s*(?:true|1)`)
	rePyprojectLicense = regexp.MustCompile(`(?m)^license\s*=`)
	rePyprojectDepItem = regexp.MustCompile(`^["'][A-Za-z0-9_.-]+`)
	reEnvKeyInCode     = regexp.MustCompile(`\bos\.(?:Getenv|LookupEnv)\(\s*["']([A-Z][A-Z0-9_]{1,})["']`)
	reEnvKeyInDoc      = regexp.MustCompile(`\b[A-Z][A-Z0-9_]{2,}\b`)
)

func addMigrationSafetyRisk(rel, text string, risk *FileRisk, add func(int, string, string)) {
	lower := strings.ToLower(rel)
	if !strings.HasSuffix(lower, ".sql") && !strings.Contains(lower, "migration") && !strings.Contains(lower, "schema") && !strings.Contains(lower, "db/migrate") {
		return
	}
	if m := reSQLDestructive.FindStringIndex(text); m != nil {
		recordArtifactFinding(risk, add, text, m[0], 10, laneDataIntegrity, "migration_safety:destructive_ops")
		if !reSQLRollbackCue.MatchString(text) {
			recordArtifactFinding(risk, add, text, m[0], 10, laneDataIntegrity, "migration_safety:no_rollback_cue")
		}
	}
	for _, m := range reSQLDeleteStmt.FindAllStringIndex(text, 3) {
		if !strings.Contains(strings.ToLower(text[m[0]:m[1]]), " where ") {
			recordArtifactFinding(risk, add, text, m[0], 10, laneDataIntegrity, "migration_safety:delete_without_where")
		}
	}
	for _, m := range reSQLUpdateStmt.FindAllStringIndex(text, 3) {
		if !strings.Contains(strings.ToLower(text[m[0]:m[1]]), " where ") {
			recordArtifactFinding(risk, add, text, m[0], 10, laneDataIntegrity, "migration_safety:update_without_where")
		}
	}
	for _, m := range reSQLCreateIndex.FindAllStringIndex(text, 3) {
		if !strings.Contains(strings.ToLower(text[m[0]:m[1]]), "concurrently") {
			recordArtifactFinding(risk, add, text, m[0], 6, laneDataIntegrity, "migration_safety:blocking_index")
		}
	}
}

func addOpenAPIContractRisk(rel, text string, risk *FileRisk, add func(int, string, string)) {
	lower := strings.ToLower(rel)
	hasSpecPath := strings.Contains(lower, "openapi") || strings.Contains(lower, "swagger")
	hasSpecMarker := reOpenAPIMarker.MatchString(text)
	if !hasSpecPath && !hasSpecMarker {
		return
	}
	if !reOpenAPIOps.MatchString(text) {
		return
	}
	hasSecurity := reOpenAPISec.MatchString(text)
	hasSchemes := reOpenAPISchemes.MatchString(text)
	if !hasSecurity {
		if hasSchemes {
			recordArtifactFinding(risk, add, text, 0, 8, laneAPIContracts, "openapi_contract:security_schemes_not_required")
		} else {
			recordArtifactFinding(risk, add, text, 0, 12, laneAPIContracts, "openapi_contract:missing_security_contract")
		}
	} else if !hasSchemes {
		recordArtifactFinding(risk, add, text, 0, 6, laneAPIContracts, "openapi_contract:security_without_schemes")
	}
	for _, m := range reOpenAPIAnonSec.FindAllStringIndex(text, 3) {
		recordArtifactFinding(risk, add, text, m[0], 10, laneAPIContracts, "openapi_contract:anonymous_security")
	}
	for _, m := range reOpenAPIServerURL.FindAllStringSubmatchIndex(text, 3) {
		host := strings.ToLower(text[m[2]:m[3]])
		if strings.HasPrefix(host, "localhost") || strings.HasPrefix(host, "127.0.0.1") || strings.HasPrefix(host, "[::1]") {
			continue
		}
		recordArtifactFinding(risk, add, text, m[0], 8, laneAPIContracts, "openapi_contract:insecure_server_url")
	}
	if m := reOpenAPIBasic.FindStringIndex(text); m != nil {
		recordArtifactFinding(risk, add, text, m[0], 6, laneAPIContracts, "openapi_contract:basic_auth_scheme")
	}
	if m := reOpenAPIImplicit.FindStringIndex(text); m != nil {
		recordArtifactFinding(risk, add, text, m[0], 6, laneAPIContracts, "openapi_contract:implicit_oauth_flow")
	}
}

func addWebSecurityRisk(text string, risk *FileRisk, add func(int, string, string)) {
	lower := strings.ToLower(text)
	if strings.Contains(lower, "cors") || strings.Contains(lower, "access-control-allow-") {
		wild := reCORSWildOrigin.FindStringIndex(text)
		creds := reCORSAllowCreds.MatchString(text)
		if wild != nil && creds {
			recordArtifactFinding(risk, add, text, wild[0], 16, laneSecurity, "cors_security:wildcard_origin_with_credentials")
		} else if wild != nil {
			recordArtifactFinding(risk, add, text, wild[0], 8, laneSecurity, "cors_security:wildcard_origin")
		}
		if ref := reCORSReflected.FindStringIndex(text); ref != nil {
			recordArtifactFinding(risk, add, text, ref[0], 10, laneSecurity, "cors_security:reflected_origin")
			if creds {
				recordArtifactFinding(risk, add, text, ref[0], 8, laneSecurity, "cors_security:reflected_origin_with_credentials")
			}
			if !reCORSVaryOrigin.MatchString(text) {
				recordArtifactFinding(risk, add, text, ref[0], 6, laneSecurity, "cors_security:missing_vary_origin")
			}
		}
	}
	if cm := reCookieSet.FindStringIndex(text); cm != nil {
		if reCookieSensitive.MatchString(text) {
			if !reCookieHttpOnly.MatchString(text) {
				recordArtifactFinding(risk, add, text, cm[0], 8, laneSecurity, "cookie_security:sensitive_cookie_missing_httponly")
			}
			if !reCookieSecure.MatchString(text) || reCookieSecureOff.MatchString(text) {
				recordArtifactFinding(risk, add, text, cm[0], 8, laneSecurity, "cookie_security:sensitive_cookie_missing_secure")
			}
			if !reCookieSameSite.MatchString(text) {
				recordArtifactFinding(risk, add, text, cm[0], 6, laneSecurity, "cookie_security:sensitive_cookie_missing_samesite")
			}
		}
		if reCookieSSNone.MatchString(text) && !reCookieSecureTrue.MatchString(text) {
			recordArtifactFinding(risk, add, text, cm[0], 12, laneSecurity, "cookie_security:samesite_none_without_secure")
		}
	}
}

func addDependencyHealthRisk(rel, text string, risk *FileRisk, add func(int, string, string)) {
	name := strings.ToLower(filepath.Base(rel))
	switch name {
	case "go.mod":
		if idx := strings.Index(text, "\nreplace "); idx >= 0 {
			recordArtifactFinding(risk, add, text, idx+1, 10, laneDependencyPolicy, "dependency_health:go_module_replace")
		} else if strings.HasPrefix(text, "replace ") {
			recordArtifactFinding(risk, add, text, 0, 10, laneDependencyPolicy, "dependency_health:go_module_replace")
		}
	case "package.json":
		var parsed map[string]any
		if err := json.Unmarshal([]byte(text), &parsed); err != nil {
			recordArtifactFinding(risk, add, text, 0, 6, laneDependencyPolicy, "dependency_health:unparseable_package_json")
			return
		}
		direct := jsonMapLen(parsed, "dependencies") + jsonMapLen(parsed, "devDependencies") + jsonMapLen(parsed, "optionalDependencies")
		if direct > 20 {
			recordArtifactFinding(risk, add, text, 0, 10, laneDependencyPolicy, "dependency_health:large_dependency_tree")
		}
		if _, ok := parsed["license"]; !ok {
			recordArtifactFinding(risk, add, text, 0, 6, laneDependencyPolicy, "dependency_health:missing_license")
		}
	case "composer.json":
		var parsed map[string]any
		if err := json.Unmarshal([]byte(text), &parsed); err != nil {
			recordArtifactFinding(risk, add, text, 0, 6, laneDependencyPolicy, "dependency_health:unparseable_composer_json")
			return
		}
		direct := jsonMapLen(parsed, "require") + jsonMapLen(parsed, "require-dev")
		if direct > 20 {
			recordArtifactFinding(risk, add, text, 0, 10, laneDependencyPolicy, "dependency_health:large_dependency_tree")
		}
		if _, ok := parsed["license"]; !ok {
			recordArtifactFinding(risk, add, text, 0, 6, laneDependencyPolicy, "dependency_health:missing_license")
		}
	case "pyproject.toml":
		if countPyprojectDeps(text) > 20 {
			recordArtifactFinding(risk, add, text, 0, 10, laneDependencyPolicy, "dependency_health:large_dependency_tree")
		}
		if strings.Contains(text, "[project]") && !rePyprojectLicense.MatchString(text) {
			recordArtifactFinding(risk, add, text, 0, 6, laneDependencyPolicy, "dependency_health:missing_license")
		}
	case "requirements.txt", "requirements.in":
		if countReqLines(text) > 20 {
			recordArtifactFinding(risk, add, text, 0, 10, laneDependencyPolicy, "dependency_health:large_dependency_tree")
		}
	}
}

func jsonMapLen(parsed map[string]any, key string) int {
	items, ok := parsed[key].(map[string]any)
	if !ok {
		return 0
	}
	return len(items)
}

func countReqLines(text string) int {
	count := 0
	for _, raw := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "-") {
			continue
		}
		count++
	}
	return count
}

func countPyprojectDeps(text string) int {
	count := 0
	inArray := false
	for _, raw := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(raw)
		if strings.HasPrefix(trimmed, "dependencies") || strings.Contains(trimmed, "dependencies = [") {
			inArray = true
		}
		if inArray && rePyprojectDepItem.MatchString(trimmed) {
			count++
		}
		if inArray && strings.Contains(trimmed, "]") {
			inArray = false
		}
	}
	return count
}

func collectDocumentedEnvVars(snap analyze.Snapshot) map[string]bool {
	documented := make(map[string]bool)
	for _, file := range snap.Files {
		if !isEnvDocPath(file.Path) {
			continue
		}
		data, ok := snap.Source(file.Path)
		if !ok {
			continue
		}
		for _, key := range reEnvKeyInDoc.FindAllString(string(data), -1) {
			documented[key] = true
		}
	}
	return documented
}

func isEnvDocPath(rel string) bool {
	lower := strings.ToLower(rel)
	name := filepath.Base(lower)
	if strings.HasPrefix(name, ".env") {
		return true
	}
	switch filepath.Ext(lower) {
	case ".env", ".example", ".md", ".txt", ".yaml", ".yml", ".toml", ".json":
	default:
		return false
	}
	for _, hint := range []string{".env", "env.example", "environment", "readme", "docs", "config", "settings", "example", "sample"} {
		if strings.Contains(lower, hint) {
			return true
		}
	}
	return false
}

func addEnvContractRisk(text string, documented map[string]bool, risk *FileRisk, add func(int, string, string)) {
	var missing []string
	firstOffset := map[string]int{}
	for _, m := range reEnvKeyInCode.FindAllStringSubmatchIndex(text, -1) {
		key := text[m[2]:m[3]]
		if documented[key] {
			continue
		}
		if _, seen := firstOffset[key]; !seen {
			firstOffset[key] = m[0]
			missing = append(missing, key)
		}
	}
	if len(missing) == 0 || (len(missing) == 1 && risk.Score == 0) {
		return
	}
	slices.Sort(missing)
	recordArtifactFinding(risk, add, text, firstOffset[missing[0]], min(len(missing)*3, 9), laneDataIntegrity, "env_contract:undocumented:"+strings.Join(missing, ","))
}
