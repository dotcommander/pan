# Concepts

Pan is a local, read-only evidence engine built around explicit bounds. Every result tells you what was inspected and what was cut off.

## Local, read-only, offline contract

Pan never contacts external LLM providers, telemetry servers, or remote APIs. It reads your local checkout and never modifies repository source files.

Only these explicit commands write files on disk:

- **User configuration:** Most analysis commands seed `pan/config.yaml` under your OS config directory on first run; `pan config init` writes it explicitly. `pan config print`, `pan config validate`, and `pan scan doctor` do not create it.
- **Derived analysis cache:** Analysis commands and `pan cache warm` store snapshots under your OS cache directory (`pan/`). `pan cache clear` deletes only the derived cache for the target repository.
- **Requested output artifacts:** `--artifact PATH`, `pan review report -o PATH`, `pan review eval -o PATH`, `pan review receipt -o PATH`, and `pan agent --outcomes PATH` write only to the paths you name.
- **Optional Git hook:** `pan context init` writes `.git/hooks/post-commit` to run `pan cache warm` unless you pass `--no-hook`.

## Absence vs. incompleteness

A zero-hit search does not prove a symbol is unused unless Pan finished capturing the repository. Check `analysis` in `--format json` output before drawing negative conclusions.

```sh
pan --format json scan overview
```

```json
{
  "schema_version": "pan/v1",
  "command": ["scan", "overview"],
  "analysis": {
    "complete": false,
    "limits": ["max_nodes"],
    "skipped": [".git (excluded)", ".work (excluded)"],
    "skipped_count": 2
  }
}
```

- **`analysis.complete`:** `true` when capture finished within every configured limit.
- **`analysis.limits`:** Names every bound reached during capture, such as `max_files`, `max_file_bytes`, `max_total_bytes`, or `max_nodes`.
- **`analysis.skipped` / `skipped_count`:** Paths excluded before parsing. Text output caps the printed list at 10 entries; JSON output carries the full sorted list.

> **Watch out:** When `complete` is `false`, an absent caller, test, or symbol means "not observed inside the captured bound," never "safe to delete." Raise the named bound in `pan/config.yaml` or run `pan scan doctor` to diagnose.

## Language and resolution tiers

Pan picks one parser per file extension from a single canonical registry (`internal/analyze/languages.go`). Resolution strength differs by language family.

| Tier | Languages | How Pan resolves evidence |
| --- | --- | --- |
| Go native AST | `go` | Uses `go/ast` and package type information. Call edges are stamped `[confirmed]` (resolved declaration) or `[lexical]` (name match). |
| Tree-sitter + `.scm` queries | `python`, `typescript`, `tsx`, `javascript`, `jsx` | Extracts symbols plus reference and import queries. Named imports resolve to edges when matched uniquely. |
| Tree-sitter symbols | `c`, `cpp`, `java`, `php`, `ruby`, `rust` | Extracts structural symbol inventories and file metrics. Cross-file call resolution is not claimed. |
| Local LSP (optional) | Configured in `lsp.languages` | `pan lsp status\|def\|refs\|hover\|symbols` spawns local servers such as `gopls`, `typescript-language-server`, `pylsp`, `rust-analyzer`, or `clangd`. |

Check `pan --format json scan graph` to inspect unresolved import references, reasons, totals, and any truncation on Python or TypeScript-family projects.

## Snapshots, cache identity, and layered exclusions

Every analysis builds or reuses a snapshot identified by a deterministic `SnapshotID`. That ID hashes captured file content stamps, effective config bounds, exclusions, and the analyzer revision—never timestamps alone.

Pass `--snapshot-source live` to bypass cache reads for a run, or run `pan cache status` to inspect freshness without rebuilding.

Exclusions stack in this order before parsing:

1. **User config:** `exclude` in `pan/config.yaml` (defaults: `.git`, `vendor`, `node_modules`, `.pan-cache`, `.work`).
2. **Repository-local overlay:** `<root>/.pan.yaml`. Its `exclude` list extends user exclusions; its `structure` block replaces user structure rules. Unknown fields are rejected.
3. **Automatic repository ignores:** Git-ignored paths and `.work/`.
4. **Per-invocation overrides:** Repeatable `--exclude-path PATH` flags (literal repo-relative files or directories, included in the cache key).

For filtering finished rows inside `pan review report` (without changing capture), use `--include` and `--exclude`, which accept path globs.

## Deterministic output and budgets

Equal snapshots and options produce byte-identical `pan/v1` envelopes. Pan sorts and deduplicates `limits`, `skipped`, and `diagnostics` before rendering.

Commands that enforce a budget report what they dropped rather than failing silently:

- **`context brief`:** Trims variable content to `--budget` bytes (default `4096`) and records `budget_info.truncations`.
- **`context task`:** Covers distinct matched goal terms before filling remaining slots by rank, estimating tokens as 1 per 4 encoded JSON bytes rounded up.
- **`context map`:** Packs ranked files and symbol summaries into `--tokens` (default `2048`) and reports `OmittedFiles`.
