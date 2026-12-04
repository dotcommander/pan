package repo

import (
	"os"
	"path/filepath"

	"golang.org/x/mod/modfile"
)

// ModulePath reads the Go module identity at root.
func ModulePath(root string) string {
	data, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		return ""
	}
	return ModulePathBytes(data)
}

// ModulePathBytes reads the module directive from a captured go.mod.
func ModulePathBytes(data []byte) string { return modfile.ModulePath(data) }
