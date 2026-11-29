# Pan

Pan is a local Go CLI that gives coding agents bounded repository evidence: build it with `just build`, then run `./pan --repo . --format json scan overview` to see a `pan/v1` report with repository counts and analysis coverage. The report may be incomplete, so its `analysis.limits` and `analysis.skipped` fields matter before you treat missing evidence as a conclusion.

| If you need to… | Start with… |
| --- | --- |
| Find or explain relevant code | `context` |
| Trace execution, dependencies, routes, or pipelines | `flow` |
| Inspect repository structure, risks, or trusted checks | `scan` |
| Build an evidence-backed review packet | `review` |
| Score retrieval against ground truth | `bench retrieval` |
| Plan cleanup or a guarded improvement | `clean` or `improve` |
| Integrate Pan with an agent | `agent schema` |

## First use

**Prerequisites:** this source checkout requires Go 1.25 and `just`. `just build` writes the project-local `./pan` binary. The first analysis command creates a user configuration file from embedded defaults if one does not already exist.

```bash
just build
./pan --repo . --format json scan overview
```

The second command emits a `pan/v1` JSON envelope. Its `result` contains `files`, `symbols`, `edges`, languages, and other snapshot-derived counts; its `analysis` object says whether the snapshot is complete and identifies any bounds or skipped paths. Pan builds that report from a bounded source snapshot; it does not run the selected repository's code.

To check whether analysis coverage is sufficient before relying on a later result, use this source-checked, unexecuted variation:

```bash
./pan --repo . scan doctor
```

For a coding agent's first query before editing, see [trace a function before editing](docs/inspect-a-repository.md#trace-a-function-before-editing). It includes a runnable Go example, a Pi prompt, and a follow-up for [HTTP changes across repositories](docs/inspect-a-repository.md#review-an-http-change-across-repositories).

## Use existing captures and tool reports

`pan context pack INPUT` compacts a supported Repomix capture while retaining every captured path. `pan --format json review import <ast-grep|jscpd|scip> INPUT` imports existing structural matches, clone reports or native semantic indexes without executing their producers or reading embedded source paths. Both accept `-` for stdin and the global `--artifact` output option.

See [context packing](docs/inspect-a-repository.md#compact-a-repomix-capture), [tool-report imports](docs/import-tool-reports.md), and [self-contained runnable examples](examples/tool-inputs/README.md). Imported-input completeness does not establish repository coverage or source freshness.

## Configuration and state

Pan stores its user configuration at `pan/config.yaml` under the platform user configuration directory. On a normal command's first run, Pan seeds that file from embedded defaults. `scan doctor` uses a read-only configuration load, so it can report configuration state without creating a missing file.

```bash
./pan config print
./pan config validate
./pan config init
```

`config init` reports an existing file as skipped unless you add `--force`. Improvement run history uses the configured `improve.state_dir`; when unset, it resolves to `pan/improve` under the same platform user configuration directory. These commands are source-checked, not executed in this documentation update.

### Invocation-only capture exclusions

Use repeatable `--exclude-path` flags to skip files or directories before capture and parsing, without editing user configuration:

```bash
./pan --repo /path/to/repo --exclude-path apps --exclude-path native/fts5_cjk/vendor context brief "context compression"
```

Paths are literal and repository-relative, not globs or recursive basename patterns. They extend the configured exclusions, participate in cache identity, and appear in analysis skip receipts. Avoid excluding tests unless you inspect the relevant tests separately. Existing `review report --exclude` globs only filter report rows after capture; they do not reduce capture work.

## What Pan does not do

Pan analyzes source; it does not execute the target repository. Bounds, exclusions, generated code, reflection, dynamic dispatch, parsing, and package-loading limits can leave evidence incomplete. An absent item in an incomplete report is not proof that the item does not exist.

## Capability reference

| Command group | What it provides |
| --- | --- |
| `context` | Bounded code retrieval, repository maps, and task-oriented context. |
| `flow` | Execution, dependency, route, and pipeline evidence. |
| `scan` | Repository and symbol inventory, risk signals, public-surface and effect reports, Git evidence, analyzer health, and trusted in-process checks. |
| `review` | Structured audit packets and reports. |
| `bench` | Deterministic benchmark harnesses over local datasets; `bench retrieval` scores Pan's retrieval and a BM25 baseline against issue-to-file ground truth. |
| `clean` | Cleanup planning, findings, completeness gaps, and guarded application. |
| `improve` | Recommendations, coverage census, proposal probing, guarded preparation and refactoring, history statistics, and JSONL export. |
| `agent` | A sequential JSONL protocol, a JSON-RPC 2.0 NDJSON service, and a machine-readable schema. |
| `cache` and `config` | Incremental-analysis cache lifecycle and configuration bootstrap, validation, and display. |

`scan checks` runs built-in, in-process checks; it does not execute repository-provided commands. Discover its checks or select `skill-contract` explicitly with these source-checked, unexecuted commands:

```bash
./pan scan checks --list
./pan scan checks --check skill-contract path/to/skill
```

`skill-contract` checks a target `SKILL.md` file or containing directory. Findings are reported in the result; an invalid selector or an execution failure returns a nonzero exit status.

## Guarded operations

Read the cleanup plan before any write:

```bash
./pan --repo /path/to/project clean plan
./pan --repo /path/to/project clean apply
```

`clean apply` is a dry run unless `--confirm` is present. With `--confirm`, Pan creates a `tar.gz` backup of every touched existing path and writes a JSON manifest before applying actions. The default archive directory is `.work/archive` in the selected repository.

`improve recommend` and `improve probe` do not apply a change. Guarded improvement preparation and refactoring use an isolated copy by default. Provider-enabled improvement commands can send selected source context to a configured OpenAI-compatible endpoint; configure a provider only when that disclosure is acceptable.

Improvement Git and toolchain commands capture output while enforcing `improve.max_stdout_bytes` (default 1 MiB) and retaining `improve.max_stderr_bytes` (default 4 KiB). Stdout overflow terminates the owned process tree and fails the operation; excess stderr is drained with explicit truncation evidence. Provider filesystem exploration excludes `.work`, `.claude`, browser state, authentication state, cookies, credentials, and secrets before reading or searching.

Each disposable improvement tree has a private sibling ownership record named `<tree-path>.pan-owner.json`, created before use. Retry rollback removes tracked changes and all generated untracked or ignored files only inside that owned tree. Attempt branch names include a unique token. Successful live attempt branches remain available for review.

If cleanup fails, the report's `retained_worktree` and `ownership_record` identify the exact retained tree and recovery record; the command also returns the cleanup error. After a crash, inspect the sibling record's `directory`, `repository`, `baseline`, and `linked` fields, plus the tree's status and attempt branch, before discarding anything. Preserve desired changes first. For a linked tree, manually run `git -C <recorded-repository> worktree remove --force <recorded-directory>` against that exact identity; for a copied tree, remove only the recorded disposable directory. Delete its ownership record only after removal succeeds. Do not globally prune worktrees or replay a proposal to recover cleanup.


## Verification and contribution

The `justfile` defines focused test and vet commands plus full-suite targets. These commands are source-checked, not executed in this documentation update:

```bash
just test ./internal/cli
just vet ./internal/cli
just test-all
just vet-all
```

Use `just build` to build the project-local binary. `just qa` runs formatting verification, repository-wide vetting, the full test suite, and a build.

## Limits

Results are bounded by configuration, and Pan reports analysis coverage with each snapshot-derived result. Review `analysis.complete`, `analysis.limits`, and `analysis.skipped` before making an absence claim. Use `pan <command> --help` to inspect a command's arguments and side effects before combining modes or enabling a guarded action.
