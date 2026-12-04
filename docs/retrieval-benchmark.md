# Retrieval benchmarks

`pan bench retrieval` scores Pan's retrieval against issue-to-file ground truth. It takes two local inputs: a SWE-bench-style JSONL dataset (`instance_id`, `repo`, `base_commit`, `problem_statement`, `patch`) and a directory of local git mirrors named `org__name`. For every instance it checks out `base_commit` with a read-only `git archive` extraction under the work directory, builds a bounded snapshot, runs the retrieval policy on the problem statement, and scores the resulting ranked paths against the gold files named in the patch. A deterministic BM25 baseline over captured source and path tokens is scored the same way.

```bash
./pan bench retrieval --dataset dataset.jsonl --mirrors ~/mirrors --repository acme/widget --limit 100
```

The result is a `pan.retrieval-bench/v1` envelope. `systems` carries per-system aggregates (recall@1/5/10/20, MRR, NDCG@10) for `pan` and `bm25`; `rows` carries bounded per-instance detail; `skipped` records every instance the run could not score, with reasons such as `mirror not found` or `checkout failed`. Skips are part of the contract: an unscored instance is never folded into an aggregate.

Properties to rely on:

- **Local and read-only.** The dataset and mirrors are local files; mirrors are only read through `git archive` (1 GiB stream cap). Pan never downloads datasets and never executes repository code.
- **Deterministic.** Reports carry no timestamps; an unchanged dataset, mirror, and analyzer revision produce an identical report. Gold paths come from `--- a/` / `+++ b/` patch headers, including deleted files.
- **Bounded.** Problem statements are capped at 64 KiB per case (`request_truncated` marks the row), detail rows are capped by `--top-rows`, and per-instance checkouts are created under the work directory (default `pan/bench` in the user cache directory) and removed after scoring.

Use `--repository` (repeatable) to restrict the run, `--policy structural-reference-graph/v1` to compare policies, and `--token-budget` to control the retrieval packet size under evaluation.

## Finding the line behind a symptom

Run the offline benchmark from a Pan checkout.

```sh
just bench-symptoms
```

The command emits a JSON `context eval` report for eight symptom questions and four exact-identifier controls. All cases use the default `structural-lexical/v1` policy and a 4,096-token task budget. The [fixture](../testdata/retrieval/pan-symptoms-v1/) contains eight unmodified Pan files from revision `837c18f57e43`. The runner verifies the captured files against their SHA-256 manifest, binds the labels to the checkout's live snapshot ID, and invokes the repository's CLI with embedded default settings. Each case records the accepted path, decisive line number, exact text, and reason for the label.

`top_five.file_rank` is the first emitted target whose path is accepted. `top_five.line_rank` is the first target whose source excerpt shows the labeled line number and text in its own file. Both use one-based ranks and report `null` for a miss. The case's truncation records remain available when a source excerpt is omitted. `aggregate.top_five_by_class` counts only anchored cases.

### Measured baseline

Both checkout paths returned the same ranks and counts with analyzer revision `resolved-calls-and-references/v4`. All eight source digests verified. Both snapshots reported `complete: false` with the `max_nodes` limit. The ranks below describe the packets Pan emitted under that limit.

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

The eight cases with a numeric file rank found the file but missed the decisive line. The other four missed both.
