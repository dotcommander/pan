# Inspect a repository

Use this guide to get a bounded starting picture of a repository, then narrow the next read or query from evidence rather than a recursive walk.

## Start with an overview

**Prerequisites:** this source checkout requires Go 1.25 and `just`. `just build` writes the project-local `./pan` binary. On a normal first analysis, Pan creates its user configuration file from embedded defaults when that file does not exist.

```bash
just build
./pan --repo . --format json scan overview
```

The second command emits a `pan/v1` JSON envelope. Its `result` contains `files`, `symbols`, `edges`, language counts, and other snapshot-derived counts. Its `analysis` object contains the completeness decision, limits, and skipped paths. Pan obtains those values from one bounded source snapshot; it does not run the target repository.

Before an absence claim, run this source-checked, unexecuted variation:

```bash
./pan --repo . scan doctor
```

`scan doctor` reports analyzer health. It uses a read-only configuration load, so it can check configuration state without creating a missing configuration file.

## Choose the next query

| You know… | Use… | What it returns |
| --- | --- | --- |
| Only the task or goal | `./pan --repo . context brief "describe the task"` | A task-oriented repository summary. |
| A bounded implementation packet | `./pan --repo . context task "describe the task" --tokens 4096` | Distinct matched goal terms, selected targets, and recorded omissions. |
| A symbol to trace | `./pan --repo . flow calls SymbolName --depth 2` | Bounded call-edge evidence; use an exact `symbol:` handle when names collide. |
| Graph reference uncertainty | `./pan --repo . --format json scan graph` | Resolved edges and bounded `unresolved` reference reasons. |
| A route to trace | `./pan --repo . flow endpoint /route` | Route-to-handler-to-test evidence. |
| A file whose change impact matters | `./pan --repo . context impact path/to/file.go` | Evidence-backed blast radius for that file. |
| A review starting point | `./pan --repo . scan risks` | A risk-ranked review queue. |
| A change's symbol-level shape | `./pan --repo . scan diff [REV]` | Per-symbol added/removed/body/signature/moved overlay over the working tree or a git range. |

`flow calls` returns direct incoming and outgoing call edges as a result list. `flow impact` returns only direct incoming callers in `{selector, edges}`; the top-level `impact` alias uses the same caller-only behavior. Both retain positive `--depth` (default `2`) for compatibility, but it is reserved: neither command currently performs multi-hop traversal. With `--format json`, ambiguous selectors produce a `pan/v1` diagnostic envelope on stdout and exit nonzero; diagnostics contain copyable handles. `context brief` accepts an approximate byte `--budget` and defaults to the `compact` detail projection. Use `--detail evidence` when a consumer needs the fuller projection, or `--detail paths` for a lightweight path list.

## Compact a Repomix capture

For supplied inputs and runnable file/stdin/artifact examples without Repomix installed, see [tool-input examples](../examples/tool-inputs/README.md).

`context pack` accepts a captured inventory without analyzing a source directory:

```bash
repomix --compress --style json --output captured.json
./pan context pack captured.json > compact.json
cat captured.json | ./pan context pack - > compact.json
./pan --artifact compact.json context pack captured.json
```

XML input requires `repomix --style xml --parsable-style`; default Repomix XML can contain unescaped source and multiple outer sections, and is rejected with a corrective error. Input is limited to 64 MiB, decoded file content to 64 MiB total and 16 MiB per file, 100,000 files, 4,096 bytes per path, 128 nesting levels, and 256 MiB rendered output. Malformed envelopes, duplicate paths/keys, unsafe paths, XML namespaces/directives and unknown outer fields fail before output. Paths inside a capture never trigger filesystem reads or extraction.

The `pan-pack/v1` JSON output keeps every captured path sorted. Each `files` entry has either a `content` string (including empty strings) or an integer `ref` resolving to `shared[ref]`. Exact whole-content sharing is used only when it reduces the complete encoded output. Complete JSON file bodies are compacted lexically; number spelling, key order, duplicate body keys and string escapes remain intact. Other content stays unchanged. `fidelity.json_compacted` names changed bodies; excessively nested bodies stay unchanged and are named in `json_depth_skipped`.

`input.sha256` identifies the exact input bytes. `coverage` guarantees the captured inventory only: original repository coverage and exclusions remain unknown. Compression, missing bodies and source-line identity cannot be recovered from a Repomix capture. `metadata` retains header, instruction, git and summary-note content as inert data (XML metadata is preserved as XML strings); those instructions are never executed. `fidelity.omitted_envelope` records removal of generated formatting guidance and the redundant directory tree. Savings depend on the capture; no file is silently dropped to meet a budget. This format remains separate from source snapshots and call-graph analysis.

## Interpret incomplete evidence

A bounded snapshot can omit files because a configured size, node, or other limit applies. It can also exclude configured paths. The useful test is not “did Pan return nothing?” but “did the relevant snapshot cover the thing I need?”

| Symptom | Cause | Solution | Prevention |
| --- | --- | --- | --- |
| A symbol or file is absent from a result. | The snapshot may be incomplete or the path may be excluded. | Read the command's `analysis` fields and run `scan doctor` when coverage is unclear. | Treat absence as a conclusion only after coverage supports it. |
| A command needs more detail than the default result shows. | Some task-oriented commands project compact output by default. | Use that command's `--detail evidence` option. | Inspect `pan <command> --help` before scripting against a result shape. |

Go call edges carry an exact `target` only when the declaration was captured and type-resolved. Interface dispatch and calls without an in-snapshot target remain lexical; a name shared by multiple declarations is not attributed to all of them. Use `context find SymbolName` to obtain an exact `symbol:` handle for `flow calls` or `flow impact` when Pan reports ambiguity.

For Python and TypeScript-family references, only uniquely matched, supported named imports become dependency edges. Unbound, shadowed, missing, or colliding candidates are listed by `scan graph` under `unresolved` with `unresolved_count` and a truncation record when the bounded list overflows. An unresolved reference is not evidence that its target is absent. `analysis.complete` remains a separate statement about discovery coverage.

`context task` tries feasible candidates for distinct matched goal terms before filling remaining slots by rank. When one target cannot fit, it tries later targets; source excerpts can be omitted with explicit truncation records. `budget.used_tokens` charges the finalized JSON packet by Pan's byte-based estimate (`ceil(encoded bytes / 4)`), not an exact model tokenizer.

`pan <command> --help` is the supported way to inspect a command's current arguments and side effects.

## Trace a function before editing

Start with the function and the change you're considering. Use the trace to
choose which caller and test to open, then run the recommended test to check the
baseline before editing. Pan captures the selected source on demand. Run this
example from the Pan checkout after `just build`.

```sh
./pan --repo . --exclude-path .work review trace \
  file:internal/scan/structure.go:Structure \
  --intent 'Preserve the oversized-file violation and include the offending path'
```

This example points to `TestStructureReportsViolations`, which checks the
violation and the offending path. Run the displayed command from the directory
on the `From` line. The `--exclude-path .work` flag keeps local work artifacts
out of this checkout's capture. If an agent's trace misses a known file, check
the capture limits and exclusions before drawing a conclusion.

Run `pan --repo ./payments --format json review trace ProcessPayment` to
find Go callers and relevant tests. If a name is ambiguous, use one of the
returned symbol handles or qualify the name with its file, for example
`file:payments/checkout.go:ProcessPayment`. Pan separates direct and linked
tests and returns one shortest witnessed path per declaration, within three
call hops.

Repeat `--client PATH` for up to eight JS/TS roots to look for a literal
same-origin `fetch` that matches a method-qualified Go `net/http` route.
The HTTP hop is a candidate and the downstream Go calls carry their own
evidence. The result preserves competing registrations and reports unavailable
roots, exclusions, and truncations. Pan reads the current bounded source from
each root independently. Deployment routing and runtime build selection remain
outside this source trace.

Use the default text view for the first caller, first test and first HTTP
candidate. The absolute file:line locations can be opened in terminals
and editors that recognize compiler-style locations. Use JSON for all
witnesses, alternatives and coverage.

Pass `--intent "change how Go call targets are recorded"` to put one Go test
recommendation first. Pan shows why the test matches and where to start reading.
A smoke-test candidate has a witnessed path with no matching intent terms.
Pan displays a `go test` command and its module directory when it can identify
the runnable test and package. Captured literal Kong commands can provide test
paths alongside ordinary Go calls.

Start Pi in the repository you want to inspect. Load the extension by absolute
path and point it at the Pan binary you want it to use.

```sh
PAN_AGENT_BIN=/absolute/path/to/pan \
  pi -e /absolute/path/to/pan-checkout/examples/agents/pi-pan.ts
```

> Use `pan_review_trace` first on `ProcessPayment`. I plan to change its
> signature, so include that intent. Show the first caller, the first test
> you'd run, and any coverage limits. Read the cited sites before
> proposing an edit.

With a shell-equipped agent, ask it to run `pan review trace` first using the
same selector and intent. The Pi tool exposes the compact trace. Use the CLI for
per-invocation exclusions, JSON evidence, and the cross-repository commands below.
Other clients can use `review/trace` over `agent serve`.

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
