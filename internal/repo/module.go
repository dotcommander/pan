package repo

import (
	"golang.org/x/mod/modfile"
)

const maxGoModBytes = 1 << 20

// ModulePath reads the Go module identity at root.
func ModulePath(root string) string {
	data, err := ReadFile(root, "go.mod", maxGoModBytes)
	if err != nil {
		return ""
	}
	return ModulePathBytes(data)
}

// ModulePathBytes reads the module directive from a captured go.mod.
func ModulePathBytes(data []byte) string { return modfile.ModulePath(data) }
