package analyze

import (
	"encoding/json"
	"path"
	"strings"
)

// ModuleResolver resolves non-relative JS/TS import specifiers through
// repo-owned declarations only: the package.json "imports" map, tsconfig
// compilerOptions.paths, a package.json self-name reference, and manual
// aliases from configuration. External packages are never guessed; Resolve
// returns nil for them.
type ModuleResolver struct {
	rules    []aliasRule // longest pattern first
	selfName string
}

// aliasRule maps an import specifier pattern to a repository path target.
// A pattern ending in "*" matches a specifier prefix; "*" in the target
// receives the matched remainder.
type aliasRule struct {
	Pattern string
	Target  string
}

// NewModuleResolver builds the resolver from captured manifest files and
// optional manual aliases (specifier -> repository path prefix). Captured
// maps snapshot paths to contents; missing package.json/tsconfig entries
// simply contribute no rules.
func NewModuleResolver(captured map[string][]byte, manual map[string]string) *ModuleResolver {
	resolver := &ModuleResolver{}
	for spec, target := range manual {
		resolver.add(spec, target)
	}
	if pkg, ok := captured["package.json"]; ok {
		resolver.addPackageJSON(pkg)
	}
	for _, name := range []string{"tsconfig.json", "jsconfig.json"} {
		if data, ok := captured[name]; ok {
			resolver.addTSConfig(data)
		}
	}
	// Longest pattern first so "#pkg/sub" outranks "#pkg".
	for i := 1; i < len(resolver.rules); i++ {
		for j := i; j > 0 && len(resolver.rules[j].Pattern) > len(resolver.rules[j-1].Pattern); j-- {
			resolver.rules[j], resolver.rules[j-1] = resolver.rules[j-1], resolver.rules[j]
		}
	}
	return resolver
}

func (r *ModuleResolver) add(pattern, target string) {
	if pattern == "" || target == "" {
		return
	}
	r.rules = append(r.rules, aliasRule{Pattern: pattern, Target: target})
}

// addPackageJSON registers package.json imports-map rules and records the
// package name for self-references. Malformed JSON contributes nothing.
func (r *ModuleResolver) addPackageJSON(data []byte) {
	var pkg struct {
		Name    string            `json:"name"`
		Imports map[string]string `json:"imports"`
	}
	if json.Unmarshal(data, &pkg) != nil {
		return
	}
	r.selfName = pkg.Name
	for pattern, target := range pkg.Imports {
		r.add(pattern, target)
	}
}

// addTSConfig registers compilerOptions.paths rules. tsconfig tolerates
// comments and trailing commas, so the file is relaxed before decoding.
func (r *ModuleResolver) addTSConfig(data []byte) {
	var cfg struct {
		CompilerOptions struct {
			Paths map[string][]string `json:"paths"`
		} `json:"compilerOptions"`
	}
	if json.Unmarshal(relaxJSONC(data), &cfg) != nil {
		return
	}
	for pattern, targets := range cfg.CompilerOptions.Paths {
		if len(targets) > 0 {
			r.add(pattern, targets[0])
		}
	}
}

// Resolve returns the candidate repository paths for one import specifier
// originating in from, or nil when the specifier is external or the
// language has no alias resolution. Candidates follow the same extension
// expansion as relative imports.
func (r *ModuleResolver) Resolve(from, module string) []string {
	switch LanguageForPath(from) {
	case LanguageJavascript, LanguageJsx, LanguageTypescript, LanguageTsx:
	default:
		return nil
	}
	if module == "" {
		return nil
	}
	if strings.HasPrefix(module, ".") {
		// Relative specifiers resolve against the importing file, matching
		// modulePaths semantics.
		if path.Ext(module) != "" {
			return []string{path.Clean(path.Join(path.Dir(from), module))}
		}
		base := path.Clean(path.Join(path.Dir(from), module))
		if base == "." || strings.HasPrefix(base, "../") {
			return nil
		}
		var paths []string
		for _, ext := range []string{".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs"} {
			paths = append(paths, base+ext, path.Join(base, "index"+ext))
		}
		return paths
	}
	base := r.base(module)
	if base == "" {
		return nil
	}
	// tsconfig paths may target bare repo-relative prefixes; normalize them
	// onto the "./" form package.json targets use. Absolute paths and
	// parent-relative targets never name a repository file.
	if path.IsAbs(base) || strings.HasPrefix(base, "../") {
		return nil
	}
	if !strings.HasPrefix(base, "./") {
		if strings.Contains(base, "/") || path.Ext(base) != "" {
			base = "./" + base
		} else {
			return nil
		}
	}
	base = path.Clean(strings.TrimPrefix(base, "./"))
	if base == "." || base == ".." || strings.HasPrefix(base, "../") {
		return nil // Rule targets must stay inside the repository root.
	}
	if path.Ext(base) != "" {
		return []string{base}
	}
	var paths []string
	for _, ext := range []string{".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs"} {
		paths = append(paths, base+ext, path.Join(base, "index"+ext))
	}
	return paths
}

// base applies the first matching rule, returning the mapped target with
// any wildcard remainder substituted, or "" when no rule matches. Exact
// patterns are consulted before wildcard patterns so "#pkg" never falls
// through to "#pkg/*".
func (r *ModuleResolver) base(module string) string {
	for pass := 0; pass < 2; pass++ {
		for _, rule := range r.rules {
			exact := !strings.HasSuffix(rule.Pattern, "*")
			if (pass == 0) != exact {
				continue
			}
			if sub, ok := matchAlias(rule.Pattern, module); ok {
				if strings.Contains(rule.Target, "*") {
					return strings.Replace(rule.Target, "*", sub, 1)
				}
				if sub == "" {
					return rule.Target
				}
				return "" // Non-wildcard target cannot absorb a subpath.
			}
		}
	}
	if r.selfName != "" && (module == r.selfName || strings.HasPrefix(module, r.selfName+"/")) {
		rest := strings.TrimPrefix(strings.TrimPrefix(module, r.selfName), "/")
		if rest == "" {
			return "./index.ts"
		}
		return "./" + rest
	}
	return ""
}

// matchAlias reports whether spec matches pattern, returning the remainder
// matched by a trailing "*".
func matchAlias(pattern, spec string) (string, bool) {
	if !strings.HasSuffix(pattern, "*") {
		if spec == pattern {
			return "", true
		}
		return "", false
	}
	prefix := strings.TrimSuffix(strings.TrimSuffix(pattern, "*"), "/")
	if spec == prefix || strings.HasPrefix(spec, prefix+"/") {
		return strings.TrimPrefix(strings.TrimPrefix(spec, prefix), "/"), true
	}
	return "", false
}

// relaxJSONC strips // and /* */ comments plus trailing commas while
// preserving string contents, so tsconfig-style JSONC decodes with
// encoding/json.
func relaxJSONC(data []byte) []byte {
	var out []byte
	inString := false
	escaped := false
	for i := 0; i < len(data); i++ {
		c := data[i]
		if inString {
			out = append(out, c)
			if escaped {
				escaped = false
			} else if c == '\\' {
				escaped = true
			} else if c == '"' {
				inString = false
			}
			continue
		}
		switch {
		case c == '"':
			inString = true
			out = append(out, c)
		case c == '/' && i+1 < len(data) && data[i+1] == '/':
			for i < len(data) && data[i] != '\n' {
				i++
			}
			if i < len(data) {
				out = append(out, '\n')
			}
		case c == '/' && i+1 < len(data) && data[i+1] == '*':
			i += 2
			for i+1 < len(data) && !(data[i] == '*' && data[i+1] == '/') {
				i++
			}
			i++ // Consume the closing slash; loop's i++ finishes the pair.
		default:
			out = append(out, c)
		}
	}
	// Drop trailing commas before } or ].
	trimmed := out[:0]
	for i := 0; i < len(out); i++ {
		c := out[i]
		if c == ',' {
			j := i + 1
			for j < len(out) && (out[j] == ' ' || out[j] == '\t' || out[j] == '\n' || out[j] == '\r') {
				j++
			}
			if j < len(out) && (out[j] == '}' || out[j] == ']') {
				continue
			}
		}
		trimmed = append(trimmed, c)
	}
	return trimmed
}
