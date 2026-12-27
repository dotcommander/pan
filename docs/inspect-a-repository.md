# Inspect a repository

Inside a Git checkout, Pan starts at the repository root. Use `--repo .` to inspect only the current directory or `--repo PATH` to select a different tree. For installation, see the [README](../README.md#install).

## Start with an overview

```sh
pan --format json scan overview
```

Read `result` for file, symbol, edge, and language counts. Read `analysis` for the scope of those counts. If a file you expected is missing, check `analysis.limits` and `analysis.skipped`, then run `pan scan doctor` to inspect analyzer health.

## Choose the next query

| Starting point | Command | What to look for |
| --- | --- | --- |
| A change described in words | `pan context brief "load configuration"` | Files to read first. Use `--detail paths` for a shorter listing. |
| A task with a context budget | `pan context task "load configuration" --tokens 4096` | Selected targets, source excerpts, and what was omitted. |
| A symbol | `pan flow calls SymbolName` | Direct incoming and outgoing calls. |
| An HTTP route | `pan flow endpoint /route` | Evidence linking a route, handler, and tests. |
| A file you plan to edit | `pan context impact path/to/file.go` | Other code affected by changes to that file. |
| A starting point for a review | `pan scan risks` | Files ranked for closer inspection. |
| A set of changes to review | `pan scan diff` | Added, removed, moved, and changed symbols in the working tree. |
| An unfamiliar architecture | `pan scan structure` | Entry points, boundaries, and dependency edges. |
| A repository to browse visually | `pan context map --tokens 1024` | A ranked, token-budgeted repository map. |

## Trace a function before editing

Run this example from a Pan source checkout to trace a change to the structure scanner. The default capture limit is too low for this example. Use `pan config init` if you do not already have a [configuration file](configuration-and-guardrails.md#inspect-configuration-first). Set the top-level `max_nodes` to `50000` in that file, then run `pan config validate`.

```sh
pan --repo . --exclude-path .work review trace \
  file:internal/scan/structure.go:Structure \
  --intent 'Preserve the oversized-file violation and include the offending path'
```

The first caller is `StructureWithOptions`. For this intent, Pan recommends `TestStructureReportsViolations`, which checks that the violation includes the offending path. Open the cited file and line, then run the suggested test command from the directory marked `From`.

In your own Go checkout, replace the selector with the name of the function or method you plan to edit. If several declarations share a name, use a returned symbol handle or qualify it as `file:path/to/file.go:Name`. Text output shows the first caller and test. Use `--format json` to see the paths Pan followed, including indirect tests up to three calls away. A smoke-test candidate has a call path to the target but no matching intent terms.

### Use the trace from Pi

Start Pi in the checkout you want it to inspect. Supply the paths to your Pan binary and the example extension.

```sh
PAN_AGENT_BIN=/absolute/path/to/pan \
  pi -e /absolute/path/to/pan-checkout/examples/agents/pi-pan.ts
```

For a function named `ProcessPayment`, try this request.

> Use `pan_review_trace` on `ProcessPayment`. I plan to change its signature. Show me the first caller, the first test you would run, and any coverage limits.

The Pi tool returns the compact trace. Use the CLI for per-run exclusions, all JSON evidence, or cross-repository queries. Other agent clients can call [`review/trace` over JSON-RPC](agent-protocols.md#find-a-caller-and-test-before-editing).

## Review an HTTP change across repositories

Before editing, add the frontend worktree to the backend trace to see observed
frontend calls linked to the Go function. Run this example from the directory
containing the sibling `payments` and `checkout-web` worktrees.

```sh
pan --repo ./payments review trace ProcessPayment --client "$PWD/checkout-web"
```

After editing a route, compare the backend working tree against a local base
while checking the frontend's current requests.

```sh
pan --repo ./payments review http --base HEAD --client "$PWD/checkout-web"
```

Repeat `--client` to include other explicit JS/TS worktrees. The result
separates requests that lost a previously observed exact method/path match
from wrong verbs, ambiguous registrations and requests with no observed match
in either version. A single removed and added endpoint with the same uniquely
bound named handler is a candidate replacement. Base locations refer to the
reported commit. Inspect `--format json` for coverage and alternative sites.
Dynamic requests, unsupported route patterns, payloads and deployment routing
remain outside exact match evidence.

## Interpret incomplete evidence

Check `analysis.complete`, `analysis.limits`, and `analysis.skipped` to see which source Pan captured. An excluded file, a size limit, or an unresolved call can explain a missing result. Then check how the command resolved and selected its results.

- **Go calls.** A confirmed `target` identifies a captured, type-resolved declaration. Interface dispatch and calls without a resolved target can remain lexical. Use `pan context find SymbolName` to disambiguate a name before using `flow calls` or `flow callers`. Both show direct edges even when you pass `--depth`. Use `review trace` to follow calls across multiple hops.
- **Python and TypeScript-family imports.** A supported named import becomes an edge when Pan can match it uniquely. Use `pan --format json scan graph` to see unresolved references, reasons, the total count, and any truncation.
- **Task budgets.** `context task` tries to cover distinct matched terms before filling remaining slots by rank. It records omitted excerpts and estimates tokens as one per four encoded JSON bytes, rounded up. For a fuller `context brief`, use `--detail evidence` and adjust its byte `--budget`.
