# Quickstart

Install Pan, verify analyzer health, and run your first code query in under two minutes.

## Install

Install with Homebrew.

```sh
brew install dotcommander/tap/pan
```

<details><summary>Build from source (Go 1.26+ and a C toolchain)</summary>

Tree-sitter grammars compile with CGO, so you need Go `1.26` or later and a C compiler.

```sh
git clone https://github.com/dotcommander/pan.git
cd pan
go build -o pan ./cmd/pan
```

To symlink `./pan` into `GOBIN` (or `GOPATH/bin`), run `just install`.

</details>

## Verify your setup

Run `pan scan doctor` inside any Git checkout. It reads configuration without creating a user config file, verifies Git availability, and runs one bounded analysis pass.

```sh
pan scan doctor
```

```text
  PAN DOCTOR  ✓ READY

  Analysis   ✓ available
  Git        ✓ available
  Config     user
  Evidence   503 files · 3536 symbols · 20254 edges

  Complete analysis
```

## Run your first three queries

1. **Orient yourself** with the repository dashboard.

   ```sh
   pan
   ```

   ```text
     PAN / pan
     Fast repository intelligence for coding agents

     START HERE
     pan review brief       inspect the repository before a review
     pan scan risks         see the highest-signal review targets
     pan scan overview      measure repository shape
     pan context map        render a token-budgeted repository map
     pan context brief      gather context for the task at hand
   ```

2. **Find files for a task** using plain English.

   ```sh
   pan context brief "load and validate configuration"
   ```

   Read the files listed under `## Ranked files`. Add `--detail paths` for a bare path list or `--detail evidence` to include symbol families and a rendered map.

3. **Trace a Go function before editing it** to see its caller and recommended test.

   ```sh
   pan review trace file:internal/scan/structure.go:Structure \
     --intent "Preserve the oversized-file violation and include the offending path"
   ```

   ```text
   Recommended test: TestStructureReportsViolations  /path/to/pan/internal/scan/structure_test.go:121:5 (intent terms match a test check)
     From /path/to/pan
     go test ./internal/scan -run '^TestStructureReportsViolations$' -count=1
   Structure  /path/to/pan/internal/scan/structure.go:105:1
   First caller: Run  /path/to/pan/internal/cli/scan.go:214:17
   First test (direct): TestStructureInfersBoundariesAndResolvesAliases  /path/to/pan/internal/scan/structure_test.go:61:17
   ```

## Raise `max_nodes` on larger repositories

Embedded defaults cap `max_nodes` (total captured symbols plus edges) at `200` to keep cold runs fast. When a scan reports `complete: false` with `limits: max_nodes`, seed and update your user config file.

```sh
pan config init
pan config print
```

Edit `max_nodes` (for example to `50000`) in the `pan/config.yaml` path printed above, then validate and warm the cache.

```sh
pan config validate
pan cache warm
```

> **Note:** `pan config init` refuses to overwrite an existing file unless you pass `--force`.

## Next steps

- Learn how completeness bounds and caching work in [Concepts](concepts.md).
- Follow task walkthroughs in [Inspect Before Editing](guides/inspect-before-editing.md).
- Wire Pan into an agent loop in [Connect an Agent](guides/connect-an-agent.md).
