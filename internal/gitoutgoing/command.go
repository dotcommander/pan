package gitoutgoing

import (
	"context"
	"os/exec"

	"github.com/dotcommander/pan/internal/gitexec"
)

type commandFactoryKey struct{}

// commandFor keeps subprocess fixtures local to an inspection context.
func commandFor(ctx context.Context, args ...string) *exec.Cmd {
	if factory, ok := ctx.Value(commandFactoryKey{}).(func(...string) *exec.Cmd); ok {
		return factory(args...)
	}
	return gitexec.Command("", args...)
}
