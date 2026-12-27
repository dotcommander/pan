# Benchmark Retrieval

Evaluate Pan's file and line ranking against local ground-truth datasets with zero network calls.

## Score SWE-bench-style datasets locally

`pan bench retrieval` scores Pan and a deterministic BM25 baseline over a local SWE-bench-style JSONL dataset (`instance_id`, `repo`, `base_commit`, `problem_statement`, `patch`). Local Git mirrors must live under `--mirrors` named `org__name`.

```sh
pan bench retrieval \
  --dataset dataset.jsonl \
  --mirrors ~/mirrors \
  --repository acme/widget \
  --limit 100
```

It emits a `pan.retrieval-bench/v1` envelope with three main sections:

- **`systems`:** Per-system aggregates (`recall@1/5/10/20`, `MRR`, `NDCG@10`) for `pan` and `bm25`.
- **`rows`:** Bounded per-instance detail rows (capped by `--top-rows`, default `50`).
- **`skipped`:** Unscored instances with reasons such as `mirror not found` or `checkout failed`. Unscored rows are never folded into aggregates.

Key guarantees and flags:

- **Local and read-only:** Mirrors are read through `git archive` with a 1 GiB stream cap into a temporary work directory (default `pan/bench` under the user cache directory) and deleted after scoring.
- **Deterministic:** Reports carry no timestamps; identical inputs and analyzer revision produce byte-identical output. Gold paths come from `--- a/` and `+++ b/` patch headers, including deleted files.
- **Bounded inputs:** Problem statements cap at 64 KiB (`request_truncated` marks the row). Use repeatable `--repository org/name` to filter repos, `--token-budget` (default `4096`) to tune packet size, and `--policy structural-reference-graph/v1` to compare policies.

## Evaluate custom repository cases and token savings

Score custom JSON evaluation cases against any local repository.

```sh
pan context eval --cases cases.json --efficiency
```

Add `--policy structural-reference-graph/v1` to compare policies, or `--efficiency` to add a modeled grep+read baseline and recall-at-budget curves.

To track packet savings over time, record `context task` runs and summarize the ledger.

```sh
pan context task "validate exclude-path flags" --tokens 4096 --record-savings
pan context savings
```

Records are appended to Pan's user cache directory comparing packet size (`used_tokens * 4`) against the full byte size of unread files covered by the packet.

## Run the frozen Pan symptom benchmark

Run the offline symptom suite from a Pan source checkout.

```sh
just bench-symptoms
```

The command emits a JSON `context eval` report over eight symptom questions and four exact-identifier controls using policy `structural-lexical/v1` and a 4,096-token budget. The [fixture](../../testdata/retrieval/pan-symptoms-v1/) holds eight unmodified Pan files from revision `837c18f57e43` verified by SHA-256 manifest.

- **`top_five.file_rank`:** One-based rank of the first emitted target whose path is accepted (`null` for a miss).
- **`top_five.line_rank`:** One-based rank of the first target whose source excerpt includes the labeled line number and exact text (`null` for a miss).
- **`aggregate.top_five_by_class`:** Counts only anchored cases.

### Measured baseline

Both checkout paths returned identical ranks with analyzer revision `resolved-calls-and-references/v4`. Both snapshots reported `complete: false` under the default `max_nodes: 200` limit.

| Query group | File hit @5 | Line hit @5 |
| --- | ---: | ---: |
| Symptom questions | 4/8 | 0/8 |
| Exact-identifier controls | 4/4 | 0/4 |

| Case ID | File rank @5 | Line rank @5 |
| --- | ---: | ---: |
| `cache-relocation` | miss | miss |
| `cache-content` | miss | miss |
| `clean-preview` | 4 | miss |
| `clean-operands` | 2 | miss |
| `agent-extra-field` | 1 | miss |
| `agent-oversize` | 1 | miss |
| `packet-no-source` | miss | miss |
| `packet-one-excerpt` | miss | miss |
| `control-cache` | 2 | miss |
| `control-clean` | 1 | miss |
| `control-agent` | 1 | miss |
| `control-packet` | 3 | miss |

Eight cases found the right file in the top five but missed the decisive line; the other four missed both.
