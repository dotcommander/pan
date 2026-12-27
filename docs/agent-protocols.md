# Agent protocols

Pan exposes a single local, read-only JSON-RPC 2.0 service over standard input and output using NDJSON (one JSON object per line). Start it with `pan agent` (or `pan agent serve`).

## Discover supported methods

From the repository you want to inspect, send a `pan/methods` request.

```sh
printf '%s\n' '{"jsonrpc":"2.0","id":1,"method":"pan/methods"}' | pan agent
```

Key methods for long coding-agent sessions:

| Method | Purpose |
| --- | --- |
| `pan/methods` | List all supported JSON-RPC methods. |
| `pan/status` | Snapshot counts, schema version, completeness, and limits. |
| `snapshot/status` | Evidence freshness, `snapshot_id`, `verified_at`, and session `rebuilds`. |
| `context/brief` | Rank files for a task intent (`intent`, optional `budget`). |
| `file/impact` | Importers, affected packages, and related tests for one file (`path`). |
| `map/render` | Token-budgeted repository map in `compact`, `verbose`, `detail`, `lines`, `xml`, or `structured`. |
| `symbol/find` | Search symbols by name, kind, or file (`query`). |
| `file/explain` | Ranking explanation and symbols for one file (`path`). |
| `file/context` | Bounded source and call context for a symbol (`query`, optional `kind`, `file`, `max_source_lines`). |
| `review/trace` | First caller, recommended test, and coverage limits for a Go function (`selector`, optional `intent`). |
| `review/query` | Filter deterministic review queue rows (`target_ids`, `focus`, `limit`). |
| `review/context` | Budgeted, AST-sliced context packet with omissions (`target_ids` or `focus`, `budget_bytes`). |
| `review/feedback` | Append a `pan.outcome/v1` label when started with `--outcomes PATH`. |

Keep stdin open across turns to reuse the verified in-memory snapshot. Every request re-verifies freshness before answering and rebuilds only if source files changed.

## Find a caller and test before editing

Send `review/trace` with a Go function or method name. In this example, replace the checkout paths and function name with your own.

```sh
printf '%s\n' '{"jsonrpc":"2.0","id":1,"method":"review/trace","params":{"selector":"ProcessPayment","intent":"change the function signature"}}' |
  pan --repo ./payments agent --client ./checkout-web
```

Supply `--client PATH` at startup for each JS/TS checkout you want to include in the HTTP trace. Omit the flag to trace Go code alone.

## Record evaluation feedback

To enable `review/feedback` writes to a local JSONL ledger, pass `--outcomes PATH` directly to `pan agent`:

```sh
pan agent --outcomes ./outcomes.jsonl
```

Without `--outcomes`, `review/feedback` returns `-32000` (`feedback ledger disabled; pass --outcomes PATH`).

## Limits and failures

Requests are capped at 1 MiB per line and 90 seconds per operation. A request timeout returns `-32000` with message `request timeout` and leaves the session open. For JSON-RPC `-32601`, check the method name against `pan/methods`.
