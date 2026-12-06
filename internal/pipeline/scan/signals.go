package scan

import (
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/dotcommander/pan/internal/pipeline/spec"
	"gopkg.in/yaml.v3"
)

// signalsFile is the on-disk shape shared by source_signals.yaml and
// store_signals.yaml: signals: { "import/prefix": "Label", ...}.
type signalsFile struct {
	Signals map[string]string `yaml:"signals"`
}

const maxOverrideFileBytes = 1 << 20

// loadSignalTable parses the embedded defaults and overlays the user file
// (<UserConfigDir>/pan/<filename>) when present; user keys win on collision.
// Malformed user overrides emit a diagnostic to stderr and fall back to defaults.
func loadSignalTable(embedded []byte, filename string) map[string]string {
	var defaults signalsFile
	if err := yaml.Unmarshal(embedded, &defaults); err != nil {
		return map[string]string{}
	}
	out := make(map[string]string, len(defaults.Signals)+8)
	for k, v := range defaults.Signals {
		out[k] = v
	}
	if path, ok := userSignalsPath(filename); ok {
		if data, err := readBoundedOverride(path); err == nil {
			var overrides signalsFile
			if err := yaml.Unmarshal(data, &overrides); err != nil {
				fmt.Fprintf(os.Stderr, "pan: ignore malformed %s: %v\n", path, err)
			} else {
				for k, v := range overrides.Signals {
					out[k] = v
				}
			}
		} else if !os.IsNotExist(err) {
			fmt.Fprintf(os.Stderr, "pan: ignore unreadable %s: %v\n", path, err)
		}
	}
	return out
}

func readBoundedOverride(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, maxOverrideFileBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxOverrideFileBytes {
		return nil, fmt.Errorf("override exceeds %d bytes", maxOverrideFileBytes)
	}
	return data, nil
}

// userSignalsPath returns the user-override path under spec.UserDir().
func userSignalsPath(filename string) (string, bool) {
	dir, err := spec.UserDir()
	if err != nil {
		return "", false
	}
	return filepath.Join(dir, filename), true
}
