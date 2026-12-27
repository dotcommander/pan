# Pan

Pan maps local repositories so developers and coding agents find the exact files, callers, and tests to read before changing code—offline and without modifying your checkout.

## See It Work

Trace a Go function with a planned change to see the exact caller, direct test, and intent-matched test command before opening an editor.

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

## Why Pan Exists

Before editing an unfamiliar codebase, developers and coding agents burn time and context grepping blind. That misses callers, tests, or frontend HTTP clients that break downstream.

Pan parses your working tree locally with Go's AST parser and 11 Tree-sitter grammars into a content-verified graph. Every answer stamps whether analysis was complete or hit a bound, so truncated evidence never looks like "nothing calls this."

## Quickstart

Install Pan with Homebrew.

```sh
brew install dotcommander/tap/pan
```

<details><summary>Build from source (Go 1.26+ and a C toolchain)</summary>

Tree-sitter bindings require CGO and a C compiler.

```sh
git clone https://github.com/dotcommander/pan.git
cd pan
go build -o pan ./cmd/pan
```

Use `./pan` in the commands below, or run `just install` to symlink `pan` into `GOBIN` (or `GOPATH/bin`).

</details>

Run `pan context brief` in any Git repository with zero configuration.

```sh
pan context brief "load and validate configuration"
```

```text
## Analysis
  complete: true   files: 503/503

## Verify
  build: go build ./...
  test:  go test ./...
  vet:   go vet ./...

## State
  branch: main   dirty: 0 file(s)
  recent:
    feat(agent): add pan/methods, context/brief, and file/impact JSON-RPC methods; update pi extension and docs

## Ranked files
  internal/cli/scan.go  score=123 class=production
  internal/config/config.go  score=203 class=production
  internal/cli/retrieval.go  score=123 class=production
  internal/cli/config.go  score=115 class=production

## Suggested commands
  pan flow calls symbol:internal/config/config.go::Default#function@72 --depth 2  # trace callers of a highly connected symbol
```

> **Watch out:** Embedded defaults cap `max_nodes` (symbols + edges) at `200` to keep cold runs fast. If `complete: false` and `limits: max_nodes` appear on a larger repository, raise `max_nodes` (for example to `50000`) in your user `pan/config.yaml`. Run `pan config print` to find the file path and `pan config validate` after editing.

## Core Workflows

### Pack a token-budgeted context map or task packet

Render a ranked repository outline that fits a strict token budget.

```sh
pan context map --tokens 180
```

```text
repository map · enriched (376 files, 3536 symbols, ~134 tokens, budget 180)

internal/analyze/model.go [imported by 164] — 20 consts, 2 funcs, 11 types
internal/analyze/cache.go [imported by 164, imports 2] — 6 consts, 12 funcs, 3 types
internal/analyze/workspace.go [imported by 164, imports 2] — 13 funcs, 1 type
internal/analyze/languages.go [imported by 164] — 5 funcs, 1 type, 2 vars
internal/analyze/snapshot.go [imported by 164, imports 1]
```

Use `pan context task "validate exclude-path flags" --tokens 4096` when you also need bounded source excerpts and omission records.

### Check who calls a symbol and what a file edit impacts

Inspect direct callers before changing a shared function signature.

```sh
pan flow callers NormalizeExcludes
```

```text
  INCOMING CALLERS  NormalizeExcludes (9)

  Instructions → NormalizeExcludes  internal/retrieval/instructions.go:45  [confirmed]
  Manifest → NormalizeExcludes  internal/analyze/manifest.go:29  [confirmed]
  MergeRepoLocal → NormalizeExcludes  internal/config/structure_rules.go:141  [confirmed]
  NewService → NormalizeExcludes  internal/lsp/service.go:105  [confirmed]
  Normalized → NormalizeExcludes  internal/config/config.go:255  [confirmed]
  SourceConfig → NormalizeExcludes  internal/analyze/workspace.go:40  [confirmed]
  Stamps → NormalizeExcludes  internal/analyze/stamps.go:37  [confirmed]
  TestExcludePathScopesCapture → NormalizeExcludes  internal/cli/exclude_path_test.go:67  [lexical]
  WithExclusions → NormalizeExcludes  internal/analyze/workspace.go:28  [confirmed]

  Complete analysis
```

`[confirmed]` marks a type-resolved declaration match; `[lexical]` marks a name match. Run `pan context impact internal/config/config.go` to see importers, affected packages, and boundaries for an entire file.

### Rank the highest-risk files before a code review

Score production files by coupling, architecture risk, and churn so you read the riskiest files first.

```sh
pan scan risks --top 3
```

```text
  REVIEW QUEUE  showing 3 of 184 scored files; truncated by --top

  1  internal/analyze/cache.go
     HIGH review priority · 61 · architecture, coupling, api-contracts, data-integrity
     package imported by 164 files

  2  internal/retrieval/eval.go
     HIGH review priority · 55 · architecture, coupling, api-contracts
     package imported by 19 files

  3  tools/bench-symptoms/main.go
     HIGH review priority · 54 · cli-ux, coupling, lifecycle-concurrency, data-integrity, test-risk
     entrypoint or command surface

  Coverage: 203/503 eligible · 184 scored · 3 returned
  Complete analysis
  → pan scan risks
```

Use `pan review brief --top 5` when you also want hygiene counts and repository verification commands in one view.

### Catch broken frontend HTTP requests across repositories

Compare backend routes against a base commit while checking explicit JS/TS client checkouts for affected requests.

```sh
pan --repo ./payments review http --base HEAD --client ./checkout-web
```

```text
HTTP review against <commit>
Candidate replacement:
Before: POST /v1/payments  routes.go:42:5 (base)
After:  POST /v2/payments  /path/to/payments/routes.go:44:5
Inspect: POST /v1/payments  /path/to/checkout-web/src/api.ts:18:10 (lost observed match)
```

Repeat `--client` to scan multiple frontend worktrees. Pass `--format json` to inspect coverage details and alternative sites.

### Serve live repository evidence to a coding agent over stdio

Start a local JSON-RPC 2.0 NDJSON session over standard input and output.

```sh
printf '%s\n' '{"jsonrpc":"2.0","id":1,"method":"pan/status"}' | pan agent
```

```json
{"jsonrpc":"2.0","id":1,"result":{"repository":"/path/to/pan","schema":"pan/v1","files":503,"symbols":3536,"edges":20254,"complete":true}}
```

Keep stdin open across turns to reuse the verified in-memory snapshot; Pan re-verifies file stamps before each answer. For Pi, load the example extension at [`examples/agents/pi-pan.ts`](examples/agents/pi-pan.ts).

## CLI & Exit Code Reference

### High-Frequency Commands

| Command | Key Flags & Defaults | What it does |
| --- | --- | --- |
| `pan` | `--repo .` | Show the repository dashboard. |
| `pan context brief [intent]` | `--budget 4096`, `--detail compact` | Rank files to read first for a task. |
| `pan context task <goal>` | `--tokens 4096`, `--consumed`, `--record-savings` | Build a goal-oriented packet with source excerpts. |
| `pan context map` | `--tokens 2048`, `--map-format enriched` | Render a token-budgeted repository map. |
| `pan context find <query>` | `--kind`, `--file`, `--top 20`, `--explain` | Search ranked symbols and disambiguate names. |
| `pan context symbol <query>` | `--lines 200`, `--calls`, `--calls-limit 10` | Show one symbol's source excerpt and callers. |
| `pan context impact <file>` | `--repo .` | Show importers, affected packages, and boundaries. |
| `pan flow callers <selector>` | `--depth 2` (direct callers only) | List direct incoming call edges for a symbol. |
| `pan flow endpoint <route>` | `--repo .` | Trace a route to its handler and tests. |
| `pan scan overview` | `--format text\|json` | Count files, symbols, edges, and languages. |
| `pan scan risks` | `--top 50`, `--language`, `--intent`, `--detail compact` | Rank files for review priority. |
| `pan scan structure` | `--boundary path=kind`, `--top 50` | Discover boundaries, entries, and dependency edges. |
| `pan scan diff [rev]` | `--top 50` | Overlay added, removed, and changed symbols over Git. |
| `pan scan doctor` | `--json` | Check config source, Git, and analyzer health. |
| `pan review brief` | `--top 50`, `--history-window`, `--refactor-signatures` | Build a bounded first-read review brief. |
| `pan review report` | `--top 25`, `--days 30`, `--preview`, `--json`, `--markdown` | Build a deterministic `pan.review-report/v1` audit report. |
| `pan review trace <selector>` | `--intent`, `--client PATH` | Trace callers, tests, and HTTP consumers of a Go function. |
| `pan review http` | `--base REF`, `--client PATH` | Check changed backend routes against JS/TS requests. |
| `pan agent [serve]` | `--client PATH`, `--outcomes PATH` | Serve JSON-RPC 2.0 NDJSON over stdio. |
| `pan cache warm` | `--cache-dir PATH` | Build and store a fresh incremental cache. |
| `pan config print` | `--repo .` | Print effective settings without creating a config file. |
| `pan commands` | — | Print the complete command catalog. |

### Global Flags & Environment

| Flag / Env | Default | What it does |
| --- | --- | --- |
| `--repo PATH` / `PAN_REPO` | `.` | Target repository root. |
| `--format` | `text` | Output format: `text` or `json`. |
| `--exclude-path PATH` | — | Skip a repo-relative path during capture; repeatable. |
| `--artifact PATH` | — | Write command output atomically to a file instead of stdout. |
| `--snapshot-source` | `auto` | Snapshot source policy: `auto` or `live`. |
| `--all` | `false` | Allow analysis of a parent directory with multiple Git repos. |
| `--standalone` | `false` | Analyze a directory that is not a Git repository. |
| `-v`, `--version` | — | Print binary and analysis schema version and quit. |

### Process Exit Codes

| Code | Name | Meaning |
| --- | --- | --- |
| `0` | `ExitSuccess` | Command completed. |
| `1` | `ExitFailure` | Usage, validation, runtime, or policy enforcement error (for example invalid config on `pan config validate` or blocked push on `pan scan git outgoing --enforce`). |
| `2` | `ExitConfig` | User configuration file could not be loaded or failed decoding. |

## Under the Hood

1. **Resolve boundary & exclusions:** Locate the Git root (or explicit `--repo` / `--standalone`), then merge user `pan/config.yaml`, repo-local `.pan.yaml`, `.gitignore`, `.work/`, and `--exclude-path`.
2. **Parse & resolve symbols:** Parse Go via `go/ast` with type-informed resolution (`[confirmed]` vs `[lexical]` edges) and 11 other languages via Tree-sitter (`c`, `cpp`, `java`, `php`, `python`, `ruby`, `rust`, `typescript`, `tsx`, `javascript`, `jsx`).
3. **Verify or warm cache:** Derive a deterministic `SnapshotID` from file content stamps, effective config, and analyzer revision; reuse the cache under the user cache directory or rebuild live.
4. **Rank & fit budget:** Score files and symbols by import centrality, call degree, Git churn, risk signals, and intent terms, trimming strictly to `--budget` bytes or `--tokens`.
5. **Seal completeness:** Emit terminal output or `pan/v1` envelopes carrying `analysis.complete`, `analysis.limits`, and `analysis.skipped`.

## Documentation

- [Quickstart](docs/quickstart.md) — Install, check analyzer health with `pan scan doctor`, and run your first queries.
- [Concepts](docs/concepts.md) — Completeness guarantees, language tiers, cache identity, and layered exclusions.
- [Inspect Before Editing](docs/guides/inspect-before-editing.md) — Trace Go changes, check blast radius, review HTTP edits, and audit risk.
- [Connect an Agent](docs/guides/connect-an-agent.md) — JSON-RPC 2.0 sessions, Pi extension, selection previews, receipts, and outcome evaluation.
- [Benchmark Retrieval](docs/guides/benchmark-retrieval.md) — SWE-bench-style local benchmarks, custom eval cases, and the Pan symptom suite.
- [Reference](docs/reference.md) — Complete CLI flags, 17 JSON-RPC methods, config keys, languages, and schemas.
