# Inspect Before Editing

Use these walkthroughs to pick the right files, trace call chains, verify blast radius, and audit changes before opening an editor or pushing code.

## Choose the right orientation command

| Starting point | Command | What it returns |
| --- | --- | --- |
| A change described in words | `pan context brief "load configuration"` | Ranked files to read first. Add `--detail paths` for bare paths or `--detail evidence` for symbol families and a map. |
| A task with a token budget | `pan context task "load configuration" --tokens 4096` | Selected targets, bounded source excerpts, and omitted items. |
| An unfamiliar repository shape | `pan scan overview` | File, symbol, edge, test, and language counts. |
| Architectural boundaries | `pan scan structure` | Entry points, boundary classifications, violations, and dependency edges. |
| A repo overview for an agent prompt | `pan context map --tokens 1024` | Token-budgeted, ranked repository map. |
| Local instructions and purpose docs | `pan context preflight .` | Applicable `AGENTS.md`/`CLAUDE.md` files and nearest purpose doc (`README.md`, `SPEC.md`). |

## Disambiguate and trace a Go function

When multiple declarations share a name, search first with `pan context find` to pick the exact file or symbol handle.

```sh
pan context find Structure --top 3
```

```text
  SYMBOL MATCHES  Structure (3)

  Structure          function   internal/scan/structure.go:105  exact
  StructureRules     struct     internal/config/structure_rules.go:18  prefix
  StructureBoundary  struct     internal/config/structure_rules.go:40  prefix

  Complete analysis
  → pan context symbol Structure
```

Next, trace the function with an `--intent` describing your edit. Pass `file:path/to/file.go:Name` (or an exact symbol handle) to avoid ambiguity.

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

Text output highlights the first caller, first test, and recommended test command; pass `--format json` to inspect indirect test paths up to three calls away. A `smoke_test_candidate` means a call path exists without matching intent terms.

For direct incoming callers or outgoing calls on one symbol, use `pan flow callers` or `pan flow calls`.

```sh
pan flow callers NormalizeExcludes
pan flow calls Structure
```

> **Watch out:** `pan flow calls` and `pan flow callers` return direct edges only, even when you pass `--depth`. Use `pan review trace` to follow multi-hop test paths.

## Measure file and Go interface blast radius

Inspect every importer, affected package, boundary, and suggested next read for a single source file.

```sh
pan context impact internal/config/config.go
```

```json
{
  "file": { "path": "internal/config/config.go", "language": "go", "package": "config", "score": 196 },
  "affected_packages": ["agent", "analyze", "bench", "cache", "cli", "config", "lsp", "main", "retrieval", "review", "scan"],
  "boundaries": ["Exit", "Filesystem", "Serialization"],
  "risk_level": "high"
}
```

When changing an exported Go interface shared across repositories, compare the provider against a local base ref and explicit consumer checkouts.

```sh
pan --repo ./payments review impact \
  --base HEAD \
  --interface ./storage.Store \
  --consumer ../billing-worker
```

Repeat `--consumer` for each downstream Go checkout you want inspected.

## Audit backend HTTP route edits against frontend repositories

Before editing a backend Go function, include sibling JS/TS checkouts in `review trace` to surface observed frontend HTTP calls linked to that handler.

```sh
pan --repo ./payments review trace ProcessPayment --client ./checkout-web
```

After editing a route, compare the backend working tree against a local base commit while checking the frontend's current requests.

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

Repeat `--client` for each JS/TS checkout. Pan separates `lost_observed_match` findings from `method_mismatch_in_observed_source`, `ambiguous_exact_match`, and `unmatched_in_observed_source` cases.

A single removed route and single added route sharing the same uniquely bound named handler appear as a `candidate_replacement`. Pass `--format json` for coverage details and alternative sites; dynamic URLs, payloads, and deployment routing stay outside exact match evidence.

## Audit risk, architecture boundaries, and outgoing Git commits

Use `pan scan` commands to focus code reviews and pre-push checks without mutating your repository.

- **Risk queue:** Rank files by coupling, churn, and architecture signals before reviewing a branch.

  ```sh
  pan scan risks --top 10
  ```

- **Structure boundaries:** Override inferred boundaries on the command line (or store them in `<root>/.pan.yaml`).

  ```sh
  pan scan structure --boundary internal/analyze=core --boundary internal/cli=app
  ```

- **Symbol-level diff:** Compare symbols added, removed, or changed in the working tree or between two commits.

  ```sh
  pan scan diff HEAD~1..HEAD
  ```

- **Outgoing content gate:** Check outgoing blobs and sensitive paths; `--enforce` exits with code `1` on findings or truncated evidence.

  ```sh
  pan scan git outgoing --revision origin/main..HEAD --enforce
  ```
