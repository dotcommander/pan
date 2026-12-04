package repo

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dotcommander/pan/internal/gitexec"
	"github.com/dotcommander/pan/internal/ownedprocess"
)

type Verification struct {
	Build string `json:"build"`
	Test  string `json:"test"`
	Vet   string `json:"vet,omitempty"`
}

const UnknownVerification = "(unknown)"

func VerifyCommands(root string) Verification {
	exists := func(name string) bool {
		info, err := os.Stat(filepath.Join(root, name))
		return err == nil && !info.IsDir()
	}
	switch {
	case exists("go.mod"):
		return Verification{"go build ./...", "go test ./...", "go vet ./..."}
	case exists("package.json"):
		return Verification{Build: "npm run build", Test: "npm test"}
	default:
		return Verification{Build: UnknownVerification, Test: UnknownVerification}
	}
}

type GitState struct {
	Branch string   `json:"branch"`
	Dirty  []string `json:"dirty,omitempty"`
	Recent []string `json:"recent,omitempty"`
}

// BriefState preserves leading porcelain status columns for both brief presenters.
func BriefState(ctx context.Context, root string, limits ownedprocess.Limits) GitState {
	raw := func(args ...string) string {
		callCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		output, err := gitexec.Run(callCtx, gitexec.Command(root, args...), limits)
		if err != nil {
			return ""
		}
		return strings.TrimRight(string(output.Stdout), "\r\n")
	}
	lines := func(output string) []string {
		if output == "" {
			return nil
		}
		return strings.Split(output, "\n")
	}
	branch := strings.TrimSpace(raw("branch", "--show-current"))
	if branch == "" {
		branch = "(none)"
	}
	return GitState{Branch: branch, Dirty: lines(raw("status", "--short")), Recent: lines(raw("log", "-3", "--format=%s"))}
}
