package cli

import (
	"fmt"

	"github.com/dotcommander/pan/internal/atomicfile"
)

// writeContextArtifact atomically replaces a regular output file. It refuses
// symlinks so an explicit CLI artifact cannot be redirected unexpectedly.
func writeContextArtifact(path string, data []byte) error {
	if path == "-" {
		return fmt.Errorf("artifact must name a file; stdout is unsupported")
	}
	return atomicfile.WriteWithOptions(path, data, 0o644, atomicfile.Options{})
}
