package codemap

import (
	"path"
	"path/filepath"
	"slices"
	"strconv"

	"github.com/dotcommander/pan/internal/analyze"
	"github.com/dotcommander/pan/internal/ranking"
)

// ArtifactData is the versioned result embedded in an HTML map envelope.
type ArtifactData struct {
	ArtifactSchemaVersion int              `json:"artifact_schema_version"`
	Kind                  string           `json:"kind"`
	Map                   StructuredOutput `json:"map"`
	Graph                 ArtifactGraph    `json:"graph"`
}

// ArtifactGraph projects resolved Go imports onto the selected map files only.
type ArtifactGraph struct {
	SchemaVersion      int                     `json:"schema_version"`
	Relation           string                  `json:"relation"`
	Resolver           string                  `json:"resolver"`
	SupportedLanguages []string                `json:"supported_languages"`
	Scope              string                  `json:"scope"`
	Nodes              []ArtifactNode          `json:"nodes"`
	Edges              []ArtifactEdge          `json:"edges"`
	OmittedTargets     []ArtifactOmittedTarget `json:"omitted_targets"`
	UnsupportedFiles   []ArtifactUnsupported   `json:"unsupported_files"`
}

// ArtifactNode groups admitted files by language and repository directory.
type ArtifactNode struct {
	ID           string   `json:"id"`
	Directory    string   `json:"directory"`
	Language     string   `json:"language"`
	PackageNames []string `json:"package_names"`
	FilePaths    []string `json:"file_paths"`
}

// ArtifactEdge records the selected files that resolve an import between nodes.
type ArtifactEdge struct {
	From          string   `json:"from"`
	To            string   `json:"to"`
	EvidenceFiles []string `json:"evidence_files"`
}

// ArtifactOmittedTarget records a resolved import whose target has no admitted Go file.
type ArtifactOmittedTarget struct {
	From            string   `json:"from"`
	TargetDirectory string   `json:"target_directory"`
	EvidenceFiles   []string `json:"evidence_files"`
	Reason          string   `json:"reason"`
}

// ArtifactUnsupported identifies an admitted file without dependency resolution.
type ArtifactUnsupported struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

// BuildArtifact retains BuildStructured's selection and projects only its
// admitted files onto the ranked Go import evidence. Neither input is mutated.
func BuildArtifact(snap analyze.Snapshot, ranked []ranking.RankedFile, opts Options) ArtifactData {
	mapped := BuildStructured(snap, ranked, opts)
	graph := ArtifactGraph{
		SchemaVersion: 1, Relation: "imports", Resolver: "pan-ranking-go-internal-imports",
		SupportedLanguages: []string{analyze.LanguageGo}, Scope: "selected-files",
		Nodes: make([]ArtifactNode, 0), Edges: make([]ArtifactEdge, 0),
		OmittedTargets: make([]ArtifactOmittedTarget, 0), UnsupportedFiles: make([]ArtifactUnsupported, 0),
	}
	byPath := make(map[string]ranking.RankedFile, len(ranked))
	for _, file := range ranked {
		byPath[filepath.ToSlash(file.Path)] = file
	}
	byID := make(map[string]*ArtifactNode)
	goDirectories := make(map[string]string)
	for _, file := range mapped.Files {
		dir := path.Dir(file.Path)
		id := artifactNodeID(file.Language, dir)
		node := byID[id]
		if node == nil {
			node = &ArtifactNode{ID: id, Directory: dir, Language: file.Language}
			byID[id] = node
		}
		node.FilePaths = append(node.FilePaths, file.Path)
		if file.Package != "" && !slices.Contains(node.PackageNames, file.Package) {
			node.PackageNames = append(node.PackageNames, file.Package)
		}
		if file.Language == analyze.LanguageGo {
			goDirectories[dir] = id
		} else {
			graph.UnsupportedFiles = append(graph.UnsupportedFiles, ArtifactUnsupported{
				Path: file.Path, Reason: "dependency-resolution-unavailable",
			})
		}
	}
	for _, node := range byID {
		slices.Sort(node.PackageNames)
		slices.Sort(node.FilePaths)
		graph.Nodes = append(graph.Nodes, *node)
	}
	slices.SortFunc(graph.Nodes, func(a, b ArtifactNode) int { return artifactCompare(a.ID, b.ID) })
	slices.SortFunc(graph.UnsupportedFiles, func(a, b ArtifactUnsupported) int { return artifactCompare(a.Path, b.Path) })

	edges := make(map[[2]string]map[string]struct{})
	omitted := make(map[[2]string]map[string]struct{})
	for _, file := range mapped.Files {
		if file.Language != analyze.LanguageGo {
			continue
		}
		from := artifactNodeID(file.Language, path.Dir(file.Path))
		for _, target := range byPath[file.Path].InternalImports {
			target = path.Clean(filepath.ToSlash(target))
			if to, ok := goDirectories[target]; ok {
				addArtifactEvidence(edges, [2]string{from, to}, file.Path)
			} else {
				addArtifactEvidence(omitted, [2]string{from, target}, file.Path)
			}
		}
	}
	for key, files := range edges {
		graph.Edges = append(graph.Edges, ArtifactEdge{From: key[0], To: key[1], EvidenceFiles: sortedArtifactEvidence(files)})
	}
	for key, files := range omitted {
		graph.OmittedTargets = append(graph.OmittedTargets, ArtifactOmittedTarget{
			From: key[0], TargetDirectory: key[1], EvidenceFiles: sortedArtifactEvidence(files), Reason: "target-not-selected",
		})
	}
	slices.SortFunc(graph.Edges, func(a, b ArtifactEdge) int {
		if n := artifactCompare(a.From, b.From); n != 0 {
			return n
		}
		return artifactCompare(a.To, b.To)
	})
	slices.SortFunc(graph.OmittedTargets, func(a, b ArtifactOmittedTarget) int {
		if n := artifactCompare(a.From, b.From); n != 0 {
			return n
		}
		return artifactCompare(a.TargetDirectory, b.TargetDirectory)
	})
	return ArtifactData{ArtifactSchemaVersion: 1, Kind: "html-map", Map: mapped, Graph: graph}
}

// Quoted components keep node IDs collision-free even when names contain separators.
func artifactNodeID(language, directory string) string {
	return strconv.Quote(language) + ":" + strconv.Quote(directory)
}

func artifactCompare(a, b string) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	default:
		return 0
	}
}

func addArtifactEvidence(groups map[[2]string]map[string]struct{}, key [2]string, file string) {
	if groups[key] == nil {
		groups[key] = make(map[string]struct{})
	}
	groups[key][file] = struct{}{}
}

func sortedArtifactEvidence(files map[string]struct{}) []string {
	out := make([]string, 0, len(files))
	for file := range files {
		out = append(out, file)
	}
	slices.Sort(out)
	return out
}
