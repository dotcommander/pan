# Pan documentation

For installation and a first query, start with the [README](../README.md#install).

| I want to… | Where to start |
| --- | --- |
| Find the right file for a task | [Choose a repository query](inspect-a-repository.md#choose-the-next-query) |
| Find a caller and test before changing a Go function | [Trace a function](inspect-a-repository.md#trace-a-function-before-editing) |
| Check a backend route change against frontend requests | [Cross-repository HTTP review](inspect-a-repository.md#review-an-http-change-across-repositories) |
| Understand a missing result | [Interpret incomplete evidence](inspect-a-repository.md#interpret-incomplete-evidence) |
| Use Pan from a coding agent | [Protocols and example requests](agent-protocols.md) |
| Set exclusions, preview cleanup, or configure a provider | [Configuration and guardrails](configuration-and-guardrails.md) |
| Use an existing Repomix capture | [Compact a capture](inspect-a-repository.md#compact-a-repomix-capture) |
| Import ast-grep, jscpd, or SCIP output | [Supported report formats](import-tool-reports.md) and [runnable examples](../examples/tool-inputs/README.md) |
| Read a review report from code | [Review report JSON](review-report-format.md) |
| Measure how well Pan finds relevant files | [Retrieval benchmarks](retrieval-benchmark.md) |

## Working on Pan

From the source checkout, use `just build` to build `./pan`. For a focused change, run the tests for the package you edited, for example `just test ./internal/cli`. The release check, `just qa`, checks formatting, vets and tests all packages, and builds the CLI.
