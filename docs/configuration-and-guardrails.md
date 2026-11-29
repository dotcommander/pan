# Configuration and guardrails

## Inspect configuration first

```sh
pan config print
pan config validate
```

`config print` shows the effective settings. Pan stores the user file at `pan/config.yaml` under the platform’s user configuration directory. Most analysis commands create it from defaults on first use. `pan scan doctor` can inspect configuration and analyzer health before that file exists.

Use `pan config init` to create the file explicitly. It preserves an existing file unless you pass `--force`. After editing settings, use `pan config validate` to check them.

## Exclude paths from a scan

```sh
pan --exclude-path vendor --exclude-path build context brief "load configuration"
```

Each `--exclude-path` takes a literal file or directory path relative to the repository root. It extends the configured exclusions for that invocation. Pan skips the path before parsing, records it in the analysis, and includes the exclusion in the cache identity. To filter rows in a finished review report, use `review report --exclude`, which accepts globs.

## Confirm before cleanup

```sh
pan clean plan
pan clean apply
```

The first command lists proposed changes. The second previews the application. To apply the actions you reviewed, add `--confirm` to `clean apply`. Pan first backs up existing paths it will touch and writes a recovery manifest. The default backup directory is `.work/archive` in the selected repository.

If the walk reaches `--max-depth` and omits eligible paths, the JSON report includes `analysis.complete: false`, a `max_depth` limit, and skipped paths. Read health scores and missing-item reports within that scope. Deliberately excluded paths and nested repositories are outside the selected scope.

`clean.protected_names` protects matching file basenames from cleanup actions. The default protects `SKILL.md` at any depth. A nonempty custom list replaces the default, so include `SKILL.md` to keep that protection. A protected file’s parent directory can still be selected for a separate action.

## Provider disclosure

`pan improve recommend` finds improvement candidates. `pan improve probe` checks a proposal. Both leave the proposed source change for a later step. Provider-backed operations can send selected source to the configured OpenAI-compatible endpoint. Provider file searches skip credentials, secrets, browser and authentication state, and local workflow directories such as `.work` and `.claude`.

Improvement preparation and refactoring use an isolated tree by default. The baseline runs `go test -json` there. By default, Pan allows 8 MiB of stdout and retains up to 4 KiB of stderr for improvement Git and toolchain commands. Exceeding the stdout limit stops the process tree and reports the effective limit. Excess stderr is drained and reported as truncated. This configuration raises the stdout limit to 16 MiB.

```yaml
improve:
  max_stdout_bytes: 16777216
```

## Recover an interrupted improvement

Run history uses `improve.state_dir`, which defaults to `pan/improve` under the platform’s user configuration directory. Each disposable tree has a sibling `<tree-path>.pan-owner.json` record. Retry rollback can remove tracked changes and generated files, including ignored files, inside that tree. Successful live attempt branches remain available for review.

If cleanup fails, use the report’s `retained_worktree` and `ownership_record` to locate the tree. After a crash, read the record’s `directory`, `repository`, `baseline`, and `linked` fields. Check the tree’s status and attempt branch, then save any work you want to keep.

For a linked tree, remove that specific worktree with `git -C <recorded-repository> worktree remove --force <recorded-directory>`. For a copied tree, remove only its recorded disposable directory. Delete the sibling record after removal succeeds.
