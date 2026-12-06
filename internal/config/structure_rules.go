package config

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

// StructureRules owns restructure-scan policy: how source directories map to
// architectural boundaries, which manifest keys declare entry points, and any
// manual import aliases not derivable from package.json or tsconfig. All
// values are configuration data; scan logic owns no repository-specific
// policy.
type StructureRules struct {
	// Boundaries maps path prefixes (optionally ending in "/*") to boundary
	// kinds: app, core, feature, shared, or test. When empty, scan structure
	// infers boundaries (src/features/<name> features, conventional core
	// directories, everything else app).
	Boundaries []StructureBoundary `yaml:"boundaries" json:"boundaries"`

	// Entries lists explicit entry-point files, repository-relative.
	Entries []string `yaml:"entries" json:"entries,omitempty"`

	// EntryManifests names package.json keys whose string or string-list
	// values declare entry points, for ecosystems beyond main/module/exports/
	// bin (for example "pi.extensions").
	EntryManifests []string `yaml:"entry_manifests" json:"entry_manifests,omitempty"`

	// Aliases maps bare import specifiers to repository-relative target
	// prefixes when neither package.json "imports" nor tsconfig paths
	// declare them (for example "#ui-framework": "src/ui/framework").
	Aliases map[string]string `yaml:"aliases" json:"aliases,omitempty"`
}

// StructureBoundary is one architectural boundary declaration.
type StructureBoundary struct {
	// Path is a repository-relative prefix. A trailing "/*" matches every
	// subtree below the prefix; the matched segment becomes the boundary
	// name for feature and test kinds.
	Path string `yaml:"path" json:"path"`

	// Kind is one of app, core, feature, shared, test.
	Kind string `yaml:"kind" json:"kind"`

	// Name overrides the derived boundary name.
	Name string `yaml:"name" json:"name,omitempty"`
}

// Validate rejects unknown boundary kinds and non-relative paths.
func (r StructureRules) Validate() error {
	for _, boundary := range r.Boundaries {
		switch boundary.Kind {
		case "", "app", "core", "feature", "shared", "test":
		default:
			return fmt.Errorf("structure boundary %q: unknown kind %q", boundary.Path, boundary.Kind)
		}
		if !filepath.IsLocal(filepath.FromSlash(boundary.Path)) || filepath.IsAbs(boundary.Path) {
			return fmt.Errorf("structure boundary %q: must be repository-relative", boundary.Path)
		}
	}
	for _, entry := range r.Entries {
		if !filepath.IsLocal(filepath.FromSlash(entry)) || filepath.IsAbs(entry) {
			return fmt.Errorf("structure entry %q: must be repository-relative", entry)
		}
	}
	return nil
}

// RepoLocalConfig is the bounded overlay a repository may declare in a root
// .pan.yaml: extra exclusions plus the structure policy for that repository.
// Values replace (structure) or extend (exclude) the user configuration.
type RepoLocalConfig struct {
	Exclude   []string        `yaml:"exclude" json:"exclude"`
	Structure *StructureRules `yaml:"structure" json:"structure"`
}

// RepoLocalFileName is the repository-local configuration file name.
const RepoLocalFileName = ".pan.yaml"

const maxRepoLocalConfigBytes = 1 << 20

// LoadRepoLocal reads <root>/.pan.yaml. It returns (nil, nil) when the file
// does not exist and an error when it exists but is malformed, oversized, or
// not a regular file, so callers can distinguish "no overlay" from "overlay rejected".
func LoadRepoLocal(root string) (*RepoLocalConfig, error) {
	path := filepath.Join(root, RepoLocalFileName)
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("stat %s: %w", RepoLocalFileName, err)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s must be a regular file", RepoLocalFileName)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", RepoLocalFileName, err)
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, maxRepoLocalConfigBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", RepoLocalFileName, err)
	}
	if len(data) > maxRepoLocalConfigBytes {
		return nil, fmt.Errorf("%s exceeds %d bytes", RepoLocalFileName, maxRepoLocalConfigBytes)
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return &RepoLocalConfig{}, nil
	}
	var local RepoLocalConfig
	if err := yamlUnmarshalStrict(data, &local); err != nil {
		return nil, fmt.Errorf("decode %s: %w", RepoLocalFileName, err)
	}
	if local.Structure != nil {
		if err := local.Structure.Validate(); err != nil {
			return nil, fmt.Errorf("%s: %w", RepoLocalFileName, err)
		}
	}
	return &local, nil
}

// yamlUnmarshalStrict rejects unknown fields so a typo in .pan.yaml fails
// loudly instead of silently dropping policy.
func yamlUnmarshalStrict(data []byte, out any) error {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	return dec.Decode(out)
}

// MergeRepoLocal applies a repository-local overlay: exclusions extend the
// user set and a declared structure policy replaces the user policy. Bounds
// and provider settings stay user-owned.
func (c Config) MergeRepoLocal(local RepoLocalConfig) Config {
	if len(local.Exclude) > 0 {
		c.Exclude = NormalizeExcludes(append(c.Exclude, local.Exclude...))
	}
	if local.Structure != nil {
		c.Structure = *local.Structure
	}
	return c
}
