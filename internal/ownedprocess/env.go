package ownedprocess

import (
	"strings"
)

// ScrubEnv removes secret-bearing environment variables from env before
// passing it to child processes that may execute untrusted repository code
// or external tools.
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
	for _, prefix := range []string{"AWS_", "PAN_", "OPENAI_", "ANTHROPIC_", "GEMINI_"} {
		if strings.HasPrefix(upper, prefix) {
			return true
		}
	}
	for _, suffix := range []string{"_API_KEY", "_TOKEN", "_SECRET", "_PASSWORD", "_AUTH_HEADER", "_PRIVATE_KEY"} {
		if strings.HasSuffix(upper, suffix) {
			return true
		}
	}
	switch upper {
	case "GOOGLE_API_KEY", "GITHUB_TOKEN", "GH_TOKEN":
		return true
	}
	return false
}
