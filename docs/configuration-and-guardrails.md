# Configuration and guardrails

Pan is strictly local, read-only, and offline. It never contacts external providers and never mutates target repositories.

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

Pan automatically excludes Git-ignored files and `.work/` scratch directories from snapshots, live captures, and workspace hygiene drift checks.
