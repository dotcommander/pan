# Connect an Agent

Pan exposes a local, read-only JSON-RPC 2.0 service over stdio so coding agents reuse verified snapshots across turns. You can also load the bundled Pi extension or drive deterministic review receipts offline.

## Run a persistent JSON-RPC 2.0 session over stdio

Start Pan with `pan agent` (or `pan agent serve`). Each request and response is one JSON line (NDJSON) capped at `1 MiB` per line and `90s` per request.

Keep stdin open across turns. Pan re-verifies source file stamps before answering each request and rebuilds the in-memory snapshot only when files changed (even same-size edits with preserved timestamps).

```sh
cat <<'EOF' | pan agent
{"jsonrpc":"2.0","id":1,"method":"pan/methods"}
{"jsonrpc":"2.0","id":2,"method":"snapshot/status"}
{"jsonrpc":"2.0","id":3,"method":"context/brief","params":{"intent":"validate config","budget":2048}}
{"jsonrpc":"2.0","id":4,"method":"file/impact","params":{"path":"internal/config/config.go"}}
EOF
```

```json
{"jsonrpc":"2.0","id":1,"result":{"jsonrpc":"2.0","methods":["map/render","map/status","symbol/find","file/explain","file/context","file/impact","context/brief","review/trace","review/query","review/context","review/feedback","pan/status","pan/methods","snapshot/status","pan/overview","pan/report","pan/symbols"]}}
{"jsonrpc":"2.0","id":2,"result":{"ready":true,"root":"/path/to/pan","schema":"pan/v1","built_at":"2026-12-27T18:00:00Z","verified_at":"2026-12-27T18:00:00Z","rebuilds":1,"source":"live","snapshot_id":"...","complete":true}}
```

Line 1 lists all 17 supported methods; line 2 proves the session built one snapshot (`rebuilds: 1`). Subsequent requests on the same stream keep `rebuilds: 1` until a source file changes.

To trace a Go function with sibling JS/TS client checkouts, pass `--client PATH` at startup (repeatable).

```sh
printf '%s\n' '{"jsonrpc":"2.0","id":1,"method":"review/trace","params":{"selector":"ProcessPayment","intent":"change the function signature"}}' |
  pan --repo ./payments agent --client ./checkout-web
```

> **Watch out:** A request exceeding `90s` returns JSON-RPC error `-32000` (`request timeout`) and leaves the session open. For `-32601`, check the method name against `pan/methods`. See [Reference](../reference.md#json-rpc-20-pan-agent-reference) for every method's exact parameters.

## Use the ready-made Pi extension

Start Pi in the target checkout with `PAN_AGENT_BIN` pointing at your Pan binary and `-e` pointing at [`examples/agents/pi-pan.ts`](../../examples/agents/pi-pan.ts).

```sh
PAN_AGENT_BIN=/absolute/path/to/pan \
  pi -e /absolute/path/to/pan-checkout/examples/agents/pi-pan.ts
```

The extension registers three read-only tools:

| Tool | Wraps | Key parameters |
| --- | --- | --- |
| `pan_context_brief` | `pan context brief` | `intent` (required), `detail` (`paths` default or `evidence`). |
| `pan_context_impact` | `pan context impact` | `file` (repo-relative path). |
| `pan_review_trace` | `pan review trace` | `selector` (name, `file:path.go:Name`, or handle), optional `intent`. |

Try this prompt inside Pi:

> Use `pan_review_trace` on `ProcessPayment`. I plan to change its signature. Show me the first caller, the first test you would run, and any coverage limits.

Use the CLI or JSON-RPC session directly when you need `--exclude-path`, full JSON evidence, or `--client` cross-repository queries.

## Run deterministic review selection, receipts, and outcome evaluation

Pan separates deterministic queue selection, host-agent coverage proof, and outcome calibration into local, schema-versioned files.

### 1. Freeze a selection preview

Emit a `pan.review-selection/v1` document before an agent starts reviewing files.

```sh
pan review report --top 25 --preview > selection.json
```

`selection.json` seals the `selection_id`, effective filter options, `analysis` completeness status, and every candidate row decision (`selected`, `filtered`, `deprioritized`). `--preview` cannot be combined with `--markdown`, `--json`, `--summary`, `--cull`, `--output`, or `--artifact`.

### 2. Validate an execution receipt

After the host agent reviews the selected rows, pass its `pan.review-execution/v1` receipt JSON to `pan review receipt`. Require **either** `--json` or `--markdown` (passing both or neither fails).

```sh
pan review receipt --selection selection.json --receipt receipt.json --markdown
```

Each selected `evidence_id` may carry one terminal disposition: `reviewed` or `skipped` (with a required reason). Unknown, duplicate, stale, or malformed rows fail validation; omitted selected rows stay visible as `partial` coverage rather than `complete`.

### 3. Record outcome verdicts during an agent session

Enable `review/feedback` writes to a local JSONL ledger by passing `--outcomes PATH` to `pan agent`.

```sh
pan agent --outcomes ./outcomes.jsonl
```

Without `--outcomes`, `review/feedback` returns `-32000` (`feedback ledger disabled; pass --outcomes PATH`). Each recorded line conforms to `pan.outcome/v1` and accepts verdict `confirmed`, `refuted`, `unknown`, or `skipped` with zero source text or file paths.

### 4. Score report calibration offline

Write a deterministic `pan.review-report/v1` document, then evaluate it against your outcome ledger. `pan review eval` requires **either** `--json` or `--markdown`.

```sh
pan review report --json -o report.json
pan review eval --report report.json --outcomes ./outcomes.jsonl --markdown
```

```text
# Pan Evaluation

- Reports: `1`; rows: `25`
- Outcomes: confirmed `4`, refuted `2`, unknown `0`, skipped `0`
- Labels: labeled `6`, found `6`, missing `0`; coverage `1.0000`
- Top-K: `15`; slots `15`; total rows `25`; distinct scores `12`; saturation `0.8000`
```

Both `pan review eval` and `pan review receipt` refuse any `-o` output path that aliases one of their input files.
