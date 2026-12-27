# Reference

Exhaustive lookup tables for Pan CLI commands, flags, exit codes, JSON-RPC 2.0 methods, configuration keys, supported languages, and versioned JSON schemas (`pan v0.17.0`, schema `pan/v1`).

## Global Flags & Environment

Every command accepts these flags before or after the subcommand.

| Flag / Env | Default | Description |
| --- | --- | --- |
| `--repo PATH` / `PAN_REPO` | `.` | Target repository root. Without it, Pan walks up to the Git root. |
| `--all` | `false` | Allow analysis of a parent directory containing multiple Git repositories (mutually exclusive with `--standalone`). |
| `--standalone` | `false` | Analyze a directory that is not a Git repository. |
| `--format` | `text` | Envelope output format: `text` or `json`. |
| `--artifact PATH` | — | Write command output atomically to `PATH` instead of stdout (`-` is rejected). |
| `--snapshot-source` | `auto` | Snapshot source policy: `auto` (cache-backed) or `live` (skip cache reads). |
| `--exclude-path PATH` | — | Skip a repo-relative path during capture; repeatable. |
| `-v`, `--version` | — | Print binary and analysis schema version and quit. |
| `PAN_AGENT_BIN` | `pan` | Binary path invoked by [`examples/agents/pi-pan.ts`](../examples/agents/pi-pan.ts). |

## Process Exit Codes

| Code | Constant | Meaning |
| --- | --- | --- |
| `0` | `ExitSuccess` | Command completed. |
| `1` | `ExitFailure` | Usage, validation, runtime, or policy enforcement error (for example invalid config on `pan config validate` or blocked push on `pan scan git outgoing --enforce`). |
| `2` | `ExitConfig` | User configuration file could not be loaded or failed decoding. |

## Complete CLI Command Reference

### Top-level commands

| Command | Flags & Args | Description |
| --- | --- | --- |
| `pan` | Global flags | Print the repository dashboard (`home`). |
| `pan commands` | — | Print the complete command catalog. |
| `pan version` | `--json` | Print binary version, schema version, and (with `--json`) build provenance. |

### `pan context` — retrieval, maps, and guidance

| Subcommand | Args & Key Flags (defaults) | Description |
| --- | --- | --- |
| `brief` | `[intent]`, `--budget 4096`, `--detail compact\|evidence\|paths` | Task-oriented repository summary. |
| `task` | `<goal>`, `--tokens 4096`, `--consumed PATH,...`, `--record-savings` | Goal-oriented packet with source excerpts. |
| `map` | `--tokens\|-t 2048`, `--map-format\|-f enriched\|compact\|verbose\|detail\|lines\|xml`, `--mode enriched\|compact`, `--intent`, `--consumed`, `--json`, `--json-structured`, `--calls`, `--calls-threshold 2`, `--calls-limit 10`, `--calls-include-tests`, `--symbol-refs`, `--explain`, `--include-tests` | Ranked, token-budgeted repository map. (`--json` and `--json-structured` are mutually exclusive.) |
| `find` | `<query>`, `--kind`, `--file`, `--top 20`, `--limit`, `--explain` | Symbol search (`kind:`/`file:` qualifiers and `symbol:` handles). `--format json` emits a raw array. |
| `symbol` | `<query>`, `--kind`, `--file`, `--lines 200`, `--max-source-lines`, `--max-output-lines 400`, `--max-output-bytes 65536`, `--calls`, `--calls-include-tests`, `--calls-limit 10` | Best symbol match with bounded source excerpt and optional lexical callers. |
| `explain` | `<file>`, `--tokens 4096` | Ranking explanation and budget placement for one file. |
| `impact` | `<file>` | Importers, affected packages, boundaries, and read-next hints. |
| `preflight` | `<target>` (required) | Resolve applicable `AGENTS.md`/`CLAUDE.md` guidance and nearest purpose doc (`README.md`, `SPEC.md`). |
| `init` | `[directory]`, `--force`, `--no-hook`, `--no-config` | Create repository-local scaffolding and an optional `.git/hooks/post-commit` cache-warm hook. |
| `eval` | `--cases PATH` (req), `--policy structural-lexical/v1`, `--efficiency` | Evaluate retrieval cases against the target repository. |
| `savings` | — | Summarize recorded `context task --record-savings` token savings. |

### `pan flow` — execution, dependencies, and routes

| Subcommand | Args & Key Flags (defaults) | Description |
| --- | --- | --- |
| `entry` | — | List `main` entry-point symbols. |
| `imports` | `--package PKG` | List import dependency edges. |
| `calls` | `<symbol>`, `--depth 2` (direct edges only) | Incoming and outgoing call edges for one symbol. |
| `callers` | `<selector>`, `--depth 2` (direct callers only) | Direct incoming callers for one symbol. |
| `graph` | `--package PKG` | Deterministic import dependency graph. |
| `endpoint` | `<route>` (for example `GET /health` or `/health`) | Route-to-handler-to-test trace. |

### `pan scan` — inventory, risk, structure, and Git evidence

Commands marked *scope* accept `--top 50`, `--language ID`, and `--intent` / `-i`.

| Subcommand | Args & Key Flags (defaults) | Description |
| --- | --- | --- |
| `overview` | — | File, symbol, edge, test, and language counts. |
| `files` | `--top 50` (`0` lists all) | Captured file inventory. |
| `symbols` | `--query`, `--top 50` (`0` lists all) | Case-insensitive symbol inventory. |
| `risks` | *scope*, `--include-class` (repeatable or `all`), `--detail compact\|evidence\|paths` | Risk-ranked review queue. |
| `surface` | *scope* | Public surface inventory. |
| `structure` | *scope*, `--boundary path=kind` (repeatable; kinds: `app`, `core`, `feature`, `shared`, `test`) | Architectural boundaries, entries, violations, and dependency edges. |
| `graph` | `--top 25` | Degree-ranked hubs, cycles, and unresolved references. |
| `effects` | *scope*, `--kind`, `--paths-only` | Side-effect and trust boundaries. |
| `hygiene` | — | Git hygiene inventory (tracked, untracked, ignored source). |
| `changes` | `--days 30`, `--top 20` | Change churn evidence over Git history. |
| `diff` | `[rev]`, `--top 50` | Symbol-level diff overlay (empty/`HEAD`: working tree; `A..B`: commit range; `R`: `R..HEAD`). |
| `orphans` | `--top 50`, `--include-unexported` | Zero-reference symbol candidates (uses LSP when available). |
| `inventory` | `--boundary NAME` (req), `--top 50` | Boundary-owner inventory (for example `Postgres`, `filesystem`, `HTTP`, `subprocess`). |
| `doctor` | `--json` | Local readiness check for config source, Git, and analysis. |
| `git worktree` | `--base REF`, `--max-items 80`, `--large-file-bytes 1048576` | Read-only local worktree, branch, range, and risk evidence. |
| `git outgoing` | `--revision REV` (req), `--max-blob-bytes 1048576`, `--enforce` | Inspect blobs and sensitive paths in outgoing revisions; `--enforce` exits `1` on findings or truncation. |

### `pan review` — audit packets, traces, HTTP checks, and receipts

| Subcommand | Args & Key Flags (defaults) | Description |
| --- | --- | --- |
| `brief` | *scope*, `--include-path` (repeatable), `--history-window`, `--refactor-signatures` | Bounded first-read audit brief. |
| `report` | `--top 25` (`0` = all up to `100`), `--max-bytes 1048576`, `--days 30`, `--patterns PATH`, `--focus REGEX`, `--include GLOB,...`, `--exclude GLOB,...`, `--inventory LANE`, `--why-top INT`, `--markdown`, `--json`, `--summary`, `--cull`, `--output\|-o -`, `--preview` | Deterministic `pan.review-report/v1` report or `--preview` `pan.review-selection/v1`. (`--markdown` and `--json` are mutually exclusive; `--preview` conflicts with format/cull/output/artifact flags.) |
| `trace` | `<selector>`, `--intent`, `--client PATH` (repeatable) | Trace callers, recommended Go test, and optional HTTP consumers. |
| `http` | `--base REF` (req), `--client PATH` (req, repeatable) | Compare changed backend routes against JS/TS requests. |
| `impact` | `--base REF` (req), `--interface PKG.IFACE` (req), `--consumer PATH` (req, repeatable) | Review downstream impact of a Go interface change. |
| `eval` | `--report PATH,...` (req), `--outcomes PATH` (req), `--json` or `--markdown` (exactly one req), `--output\|-o -` | Evaluate an outcome ledger against report documents (`pan.eval/v1`). |
| `receipt` | `--selection PATH` (req), `--receipt PATH` (req), `--json` or `--markdown` (exactly one req), `--output\|-o -` | Validate a host-agent execution receipt (`pan.review-execution/v1`). |

### `pan lsp`, `pan bench`, `pan agent`, `pan cache`, `pan config`

| Command | Args & Key Flags (defaults) | Description |
| --- | --- | --- |
| `lsp status` | — | Detect configured language servers for the repo. |
| `lsp def\|refs\|hover` | `<file> <line> <ident-or-col>` | Query definition, references, or hover (1-based line + identifier, or 0-based line + UTF-16 column). |
| `lsp symbols` | `<file>` | Document symbols for one file. |
| `bench retrieval` | `--dataset PATH` (req), `--mirrors DIR` (req), `--repository org/name` (repeatable), `--limit 0`, `--work DIR`, `--top-rows 50`, `--token-budget 4096`, `--policy structural-lexical/v1\|structural-reference-graph/v1` | Score Pan vs BM25 over a local SWE-bench-style JSONL dataset (`pan.retrieval-bench/v1`). |
| `agent [serve]` | `--client PATH` (repeatable), `--outcomes PATH` | Serve JSON-RPC 2.0 NDJSON over stdio (`serve` is default). |
| `cache status` | `--cache-dir PATH` | Report cache freshness without building. |
| `cache warm` | `--cache-dir PATH` | Build and store a fresh incremental cache. |
| `cache clear` | `--cache-dir PATH` | Delete the derived cache for the target repository. |
| `config init` | `--path PATH`, `--force` | Seed user config file from embedded defaults. |
| `config validate` | `--path PATH` | Validate a config file without writing (exits `1` if missing or invalid). |
| `config print` | — | Print effective normalized config without creating a file. |

## JSON-RPC 2.0 `pan agent` Reference

Protocol framing is NDJSON over stdin/stdout (one JSON object per line, `jsonrpc: "2.0"`, string or numeric `id`, unknown top-level fields rejected). Requests cap at `1 MiB` per line and `90s` per operation.

### Methods (all 17)

| Method | Params | Result |
| --- | --- | --- |
| `pan/methods` | none | `{jsonrpc, methods}` listing all 17 method names. |
| `pan/status` | none | `{repository, schema, files, symbols, edges, complete, limits?}`. |
| `snapshot/status` | none | `{ready, root, schema, built_at, verified_at, rebuilds, source, snapshot_id, complete, limits?, skipped_count?}`. |
| `pan/overview` | none | Repository overview counts (`scan.OverviewReport`). |
| `pan/report` | none | Deterministic `pan.review-report/v1` document. |
| `pan/symbols` | `query?` (string), `top?` (`1..500`, default `50`) | `{total, symbols, truncations?}`. |
| `context/brief` | `intent?` (string), `budget?` (int, `>= 0`) | `{entries, coverage, budget, map, next_commands?}`. |
| `file/impact` | `path` (non-empty string) | File impact object (`imports`, `imported_by`, `affected_packages`, `boundaries`, `read_next`). |
| `map/render` | `format?` (`""`\|`compact`\|`verbose`\|`detail`\|`lines`\|`xml`\|`structured`) | `{content}` rendered map string. |
| `map/status` | none | `{built_at, stale, root}`. |
| `symbol/find` | `query` (non-empty string) | `{matches}` on hits, or find explanation report on a miss. |
| `file/explain` | `path` (non-empty string) | Ranking explanation and budget placement for one file. |
| `file/context` | `query` (req), `kind?`, `file?`, `max_source_lines?` | Bounded symbol source and call context (up to 10 callers). |
| `review/trace` | `selector` (non-empty string), `intent?` (string) | First-read trace (`target`, `caller`, `test`, `test_recommendation`, `service`, `limits`). |
| `review/query` | `target_ids?` (`[]string`), `focus?`, `limit?` (`1..100`) | `{report_id, count, summaries}`. |
| `review/context` | `budget_bytes` (`1..1048576`, req), `target_ids?`, `focus?` | Budgeted AST-sliced context packet with omissions. |
| `review/feedback` | `report_id`, `evidence_id`, `verdict` (`confirmed`\|`refuted`\|`unknown`\|`skipped`), `files_opened`, `tool_calls`, `review_ms` | `{recorded: true}` (requires `--outcomes PATH`). |

### Error codes

| Code | Name | Common triggers |
| --- | --- | --- |
| `-32700` | Parse error | Malformed JSON, trailing tokens, or request line > `1 MiB` (`request too large`). |
| `-32600` | Invalid request | Unknown top-level field, missing/non-`"2.0"` `jsonrpc`, invalid `id`, missing `method`. |
| `-32601` | Method not found | Unrecognized method name. |
| `-32602` | Invalid params | Missing required field, unknown param on strict methods, or out-of-range `limit`/`top`/`budget_bytes`. |
| `-32000` | Server error | `request timeout` (`90s`), `feedback ledger disabled; pass --outcomes PATH`, or analysis error. |

## Configuration Reference

User config lives at `pan/config.yaml` under the platform config directory (`os.UserConfigDir()`). Repository-local `<root>/.pan.yaml` accepts only `exclude` (extends user list) and `structure` (replaces user rules), decoded strictly with a `1 MiB` cap.

### Top-level keys (`pan/config.yaml`)

| Key | Type | Default (`default-config.yaml`) | Notes |
| --- | --- | --- | --- |
| `max_files` | `int` | `100000` | Maximum captured files. |
| `max_file_bytes` | `int64` | `1048576` | Per-file byte cap (1 MiB). |
| `max_total_bytes` | `int64` | `262144000` | Total captured byte cap (250 MiB). |
| `max_nodes` | `int` | `200` | Combined symbol + edge cap. Raise (for example `50000`) on large repos. |
| `max_instructions` | `int` | `1000` | Maximum captured instruction files (`AGENTS.md`/`CLAUDE.md`). |
| `command_timeout` | `duration` | `30s` | Per-command execution timeout. |
| `output_budget` | `int` | `65536` | Default output byte budget (64 KiB). |
| `exclude` | `[]string` | `[.git, vendor, node_modules, .pan-cache, .work]` | Repo-relative path exclusions. Allowed in `.pan.yaml`. |

### Nested sections

| Section / Key | Default | Notes |
| --- | --- | --- |
| `lsp.max_frame_bytes` | `33554432` | Max LSP JSON-RPC frame (32 MiB). |
| `lsp.max_header_line_bytes` | `8192` | Max single LSP header line. |
| `lsp.max_header_bytes` | `16384` | Max combined LSP headers. |
| `lsp.max_headers` | `64` | Max LSP header count. |
| `lsp.status_max_depth` | `3` | Directory depth scanned by `lsp status`. |
| `lsp.timeout` | `20s` | Per-LSP-query timeout. |
| `lsp.languages[]` | `go`, `typescript`, `javascript`, `python`, `rust`, `c`, `cpp` | Entries define `language`, dotted `file_types`, `root_markers`, and preferred `servers`. |
| `outgoing_git.timeout` | `30s` | Timeout for `scan git outgoing` subprocesses. |
| `outgoing_git.max_log_bytes` | `16777216` | Max Git log bytes (16 MiB). |
| `outgoing_git.max_header_bytes` | `4096` | Max Git object header bytes. |
| `outgoing_git.max_stderr_bytes` | `4096` | Max captured Git stderr bytes. |
| `structure.boundaries[]` | `[]` | Allowed in `.pan.yaml`. `{path, kind, name?}` where `kind` is `app`, `core`, `feature`, `shared`, or `test`. |
| `structure.entries[]` | `[]` | Allowed in `.pan.yaml`. Explicit repo-relative entry-point files. |
| `structure.entry_manifests[]` | `[]` | Allowed in `.pan.yaml`. Extra `package.json` keys naming entry points (for example `pi.extensions`). |
| `structure.aliases` | `{}` | Allowed in `.pan.yaml`. Bare import prefix overrides (`#ui-framework: src/ui/framework`). |

## Supported Languages & Versioned JSON Schemas

### Canonical language IDs (`internal/analyze/languages.go`)

| Language ID | Extensions | Parser |
| --- | --- | --- |
| `go` | `.go` | Go AST + type-informed resolution |
| `c` | `.c`, `.h` | Tree-sitter (`c`) |
| `cpp` | `.cc`, `.cpp`, `.cxx`, `.hh`, `.hpp`, `.hxx` | Tree-sitter (`cpp`) |
| `java` | `.java` | Tree-sitter (`java`) |
| `php` | `.php` | Tree-sitter (`php`) |
| `python` | `.py` | Tree-sitter (`python`) + `.scm` reference queries |
| `ruby` | `.rb` | Tree-sitter (`ruby`) |
| `rust` | `.rs` | Tree-sitter (`rust`) |
| `typescript` | `.ts` | Tree-sitter (`typescript`) + `.scm` reference queries |
| `tsx` | `.tsx` | Tree-sitter (`tsx`) + `.scm` reference queries |
| `javascript` | `.js`, `.mjs`, `.cjs` | Tree-sitter (`typescript`) + `.scm` reference queries |
| `jsx` | `.jsx` | Tree-sitter (`tsx`) + `.scm` reference queries |
| `unknown` | Any other extension | Not parsed |

### Versioned JSON schemas

| Schema identifier | Producer | Consumer |
| --- | --- | --- |
| `pan/v1` | Standard envelope (`render.Envelope`) | CLI callers and JSON scripts |
| `pan.review-report/v1` | `pan review report --json`, `pan/report` | `pan review eval --report` |
| `pan.review-selection/v1` | `pan review report --preview` | `pan review receipt --selection` |
| `pan.review-execution/v1` | Host agents; validated by `pan review receipt` | Review audit pipelines |
| `pan.outcome/v1` | `pan agent --outcomes` (`review/feedback`) | `pan review eval --outcomes` |
| `pan.eval/v1` | `pan review eval --json` | Calibration tracking |
| `pan.retrieval-bench/v1` | `pan bench retrieval` | Retrieval evaluation |
