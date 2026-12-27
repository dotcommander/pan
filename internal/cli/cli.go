// Package cli defines pan's Kong command taxonomy: global flags, command
// groups, input validation, envelope emission, and exit-code mapping.
package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/alecthomas/kong"
	"github.com/dotcommander/pan/internal/analyze"
	"github.com/dotcommander/pan/internal/config"
	"github.com/dotcommander/pan/internal/render"
	"github.com/dotcommander/pan/internal/sys"
)

// Documented process exit codes (see README.md).
const (
	ExitSuccess = 0 // command completed
	ExitFailure = 1 // usage, validation, or runtime error
	ExitConfig  = 2 // configuration could not be loaded
)

// binaryVersion is the human-readable pan binary version.
const binaryVersion = "v0.16.0"

const (
	formatJSON     = "json"
	outputKey      = "output"
	formatKey      = "format"
	homeCommand    = "home"
	doctorCommand  = "doctor"
	versionCommand = "version"
	scanCommand    = "scan"
)

// Root is the pan application model: global flags plus the command groups.
type Root struct {
	VersionFlag    kong.VersionFlag `name:"version" short:"v" help:"Print binary and analysis schema version and quit."`
	Repo           string           `name:"repo" default:"." type:"path" env:"PAN_REPO" help:"Target repository root; maps the source audit directory selector."`
	AllRepos       bool             `name:"all" help:"Explicitly allow analysis of a parent directory containing multiple repositories."`
	Standalone     bool             `name:"standalone" help:"Explicitly analyze a directory that is not a Git repository."`
	Format         string           `name:"format" default:"text" enum:"text,json" help:"Output format for command results; maps the source audit JSON selector."`
	Artifact       string           `name:"artifact" type:"path" help:"Write command output atomically to this file instead of stdout."`
	SnapshotSource string           `name:"snapshot-source" enum:"auto,live" default:"auto" help:"Snapshot source policy."`
	ExcludePaths   []string         `name:"exclude-path" sep:"none" help:"Skip a repo-relative path during capture; repeat for multiple paths."`

	Context  ContextCmd    `cmd:"" help:"Task-oriented code retrieval and maps."`
	Flow     FlowCmd       `cmd:"" help:"Execution, dependency, and route evidence."`
	Scan     ScanCmd       `cmd:"" help:"Repository inventory, risk, hygiene, and surface discovery."`
	Review   ReviewCmd     `cmd:"" help:"Structured audit packets and reports."`
	Lsp      ContextLspCmd `cmd:"" help:"Bounded language-server queries."`
	Bench    BenchCmd      `cmd:"" help:"Deterministic benchmark harnesses over local datasets."`
	Agent    AgentCmd      `cmd:"" help:"JSON-RPC 2.0 NDJSON protocol for coding agents."`
	Cache    CacheCmd      `cmd:"" help:"Incremental-analysis cache lifecycle."`
	Config   ConfigCmd     `cmd:"" help:"Configuration bootstrap and validation."`
	Commands CommandsCmd   `cmd:"" help:"Show the complete command catalog."`
	Home     HomeCmd       `cmd:"" default:"1" hidden:""`

	Version VersionCmd `cmd:"" help:"Print binary and analysis schema version."`
}

// Deps carries the runtime collaborators injected into command Run methods.
type Deps struct {
	Workspace          analyze.Workspace
	Out                io.Writer
	Err                io.Writer
	In                 io.Reader
	LoadConfig         func() (config.Config, error)
	LoadReadOnlyConfig func() (config.Config, error)
}

// Run parses args against the taxonomy and executes the selected command.
func Run(ctx context.Context, args []string, deps Deps) error {
	if deps.Err == nil {
		deps.Err = os.Stderr
	}
	root := &Root{}
	var exitCode *int
	parser, err := kong.New(root,
		kong.Name("pan"),
		kong.Description("Fast, read-only repository evidence engine for coding agents."),
		kong.UsageOnError(),
		kong.Help(panHelpPrinter),
		kong.Writers(deps.Out, deps.Err),
		kong.Exit(func(code int) {
			exitCode = &code
		}),
		kong.Vars{"version": fmt.Sprintf("pan %s schema %s", binaryVersion, analyze.SchemaVersion)},
		kong.BindTo(ctx, (*context.Context)(nil)),
	)
	if err != nil {
		return err
	}
	kctx, err := parser.Parse(args)
	if exitCode != nil {
		if *exitCode == 0 {
			return nil
		}
		return &ExitError{Code: *exitCode, Err: err}
	}
	if err != nil {
		return err
	}
	if err := validateExclusionPaths(root.ExcludePaths); err != nil {
		return err
	}
	if root.Artifact == "-" {
		return fmt.Errorf("artifact must name a file; stdout is unsupported")
	}
	path := commandPath(kctx)
	if requiresRepositoryBoundary(path) {
		if err := prepareRepositoryTarget(root, args, os.Getenv("PAN_REPO")); err != nil {
			return err
		}
	}
	loader := deps.LoadConfig
	if (slices.Equal(path, []string{scanCommand, doctorCommand}) || slices.Equal(path, []string{"config", "print"})) && deps.LoadReadOnlyConfig != nil {
		loader = deps.LoadReadOnlyConfig
	}
	if loader != nil && requiresConfigLoader(path) {
		cfg, err := loader()
		if err != nil {
			return &ExitError{Code: ExitConfig, Err: err}
		}
		deps.Workspace = analyze.Workspace{Config: cfg, LiveOnly: root.SnapshotSource == "live"}
	} else if root.SnapshotSource == "live" {
		deps.Workspace.LiveOnly = true
	}
	deps.Workspace = deps.Workspace.WithExclusions(root.ExcludePaths)
	timeout := 10 * time.Minute
	if cfgTimeout := deps.Workspace.Config.Normalized().CommandTimeout; cfgTimeout > 0 {
		timeout = cfgTimeout
	}
	runCtx, cancel := commandContext(ctx, path, timeout)
	defer cancel()
	kctx.BindTo(runCtx, (*context.Context)(nil))
	if root.Artifact == "" {
		return kctx.Run(deps)
	}
	var artifact bytes.Buffer
	artifactDeps := deps
	artifactDeps.Out = &artifact
	if err := kctx.Run(artifactDeps); err != nil {
		return err
	}
	return writeContextArtifact(root.Artifact, artifact.Bytes())
}

func requiresConfigLoader(path []string) bool {
	if metadataCommand(path) {
		return false
	}
	if len(path) == 1 && path[0] == "commands" {
		return false
	}
	if slices.Equal(path, []string{"config", "init"}) || slices.Equal(path, []string{"config", "validate"}) {
		return false
	}
	return true
}

func requiresRepositoryBoundary(path []string) bool {
	if metadataCommand(path) || (len(path) == 1 && path[0] == "commands") {
		return false
	}
	return !slices.Equal(path, []string{"config", "init"}) &&
		!slices.Equal(path, []string{"config", "validate"}) &&
		!slices.Equal(path, []string{"config", "print"})
}

func displayRepo(repo string) string {
	if abs, err := filepath.Abs(repo); err == nil {
		return abs
	}
	return repo
}

func writeContextArtifact(path string, data []byte) error {
	if path == "-" {
		return fmt.Errorf("artifact must name a file; stdout is unsupported")
	}
	return sys.WriteWithOptions(path, data, 0o644, sys.Options{})
}

type HomeCmd struct{}

func (HomeCmd) Run(root *Root, deps Deps, _ context.Context) error {
	return writeHome(deps.Out, root.Repo)
}

type CommandsCmd struct{}

func (CommandsCmd) Run(kctx *kong.Context, deps Deps) error {
	return writeCommandCatalog(deps.Out, kctx.Model)
}

func metadataCommand(path []string) bool {
	return len(path) == 1 && (path[0] == versionCommand || path[0] == homeCommand)
}

type ExitError struct {
	Code int
	Err  error
}

func (e *ExitError) Error() string { return e.Err.Error() }
func (e *ExitError) Unwrap() error { return e.Err }

func ExitCode(err error) int {
	if err == nil {
		return ExitSuccess
	}
	var exitErr *ExitError
	if errors.As(err, &exitErr) {
		return exitErr.Code
	}
	return ExitFailure
}

func commandPath(kctx *kong.Context) []string {
	var path []string
	for node := kctx.Selected(); node != nil && node.Type == kong.CommandNode; node = node.Parent {
		path = append(path, node.Name)
	}
	slices.Reverse(path)
	return path
}

func emit(kctx *kong.Context, root *Root, deps Deps, snap analyze.Snapshot, result any) error {
	envelope := render.NewEnvelope(commandPath(kctx), snap.Root, snap.Status, result, snap.Diagnostics)
	return render.Write(deps.Out, root.Format, envelope)
}

func emitResult(kctx *kong.Context, root *Root, deps Deps, repository string, result any) error {
	envelope := render.NewEnvelope(commandPath(kctx), repository, analyze.Status{Complete: true}, result, nil)
	return render.Write(deps.Out, root.Format, envelope)
}

func emitDiagnostics(kctx *kong.Context, root *Root, deps Deps, result any, messages []string) error {
	diagnostics := make([]analyze.Diagnostic, 0, len(messages))
	for _, message := range messages {
		diagnostics = append(diagnostics, analyze.Diagnostic{Level: "error", Message: message})
	}
	envelope := render.NewEnvelope(commandPath(kctx), displayRepo(root.Repo), analyze.Status{}, result, diagnostics)
	return render.Write(deps.Out, root.Format, envelope)
}

type VersionCmd struct {
	JSON bool `name:"json" help:"Emit binary version, schema version, and build provenance as JSON."`
}

func (c VersionCmd) Run(deps Deps) error {
	if c.JSON {
		return json.NewEncoder(deps.Out).Encode(struct {
			Version string `json:"version"`
			Schema  string `json:"schema_version"`
			sys.BuildInfo
		}{Version: binaryVersion, Schema: analyze.SchemaVersion, BuildInfo: sys.ReadBuildInfo()})
	}
	_, err := fmt.Fprintf(deps.Out, "pan %s schema %s\n", binaryVersion, analyze.SchemaVersion)
	return err
}
