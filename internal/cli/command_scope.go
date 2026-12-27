package cli

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/dotcommander/pan/internal/scan"
)

// AuditScope is the single shared selector across audit/scan/review commands.
type AuditScope struct {
	Top      int    `name:"top" default:"50" help:"Maximum items to emit; 0 lists all bounded results."`
	Language string `name:"language" help:"Restrict evidence to one supported language ID."`
	Intent   string `name:"intent" short:"i" help:"Rerank admitted files for this audit intent."`
}

func (s AuditScope) Options() scan.AuditOptions {
	return scan.AuditOptions{Limit: s.Top, Language: s.Language, Intent: s.Intent}
}

func validateExclusionPaths(paths []string) error {
	for _, value := range paths {
		cleaned := filepath.ToSlash(filepath.Clean(strings.TrimSpace(value)))
		if filepath.IsAbs(cleaned) || cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
			return fmt.Errorf("--exclude-path must name a path inside the repository: %q", value)
		}
	}
	return nil
}

func commandContext(parent context.Context, path []string, timeout time.Duration) (context.Context, context.CancelFunc) {
	if isLongLivedCommand(path) {
		return parent, func() {}
	}
	return context.WithTimeout(parent, timeout)
}

func isLongLivedCommand(path []string) bool {
	return len(path) >= 1 && path[0] == "agent"
}
