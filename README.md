# Pan

Pan helps developers and coding agents find the code to read before a change. Describe a task to find related files. For a Go function, Pan can also show which functions call it and which tests use it.

## Install Pan

To install Pan with Homebrew, run this command.

```sh
brew install dotcommander/tap/pan
```

To build Pan from source, use Go 1.26 or later and a C toolchain. Run `just build` in the Pan repository. Use `./pan` in the examples if you build Pan from source.

## Find the files for a task

Replace the example question with your question. Run the command in your repository.

```sh
pan context brief "how is configuration loaded?"
```

Read the files that Pan lists. By default, Pan starts at the root of the Git repository. To select a different directory, use `--repo PATH`.

## Trace a Go function

Replace `LoadConfig` with the name of your function. Use `--intent` to describe the change you plan to make.

```sh
pan review trace LoadConfig --intent "change how missing config files are handled"
```

If Pan finds a caller or a test, it shows the file and line. Read each line that Pan lists. If Pan suggests a test command, run it from the directory in the `From` field.

[See an example from the Pan source code](docs/inspect-a-repository.md#trace-a-function-before-editing).

## Other commands

| Task | Command |
| --- | --- |
| Count files by language. | `pan scan overview` |
| Find where the code starts and how its parts connect. | `pan scan structure` |
| Save a code map that you can open offline. | `pan context map --map-format html --output map.html` |
| Find frontend requests that a change to a backend route could affect. | `pan review http --base HEAD --client ../frontend` |
| List the operations that a coding agent can request. | `pan agent schema` |

## Check a missing result

An incomplete scan can miss a file, a caller, or a test. Use `--format json` to get the scan results in JSON.

```sh
pan --format json scan overview
```

Check these fields before you decide that a file, a caller, or a test is missing.

- `analysis.limits` lists the limits that Pan reached during the scan.
- `analysis.skipped` lists the paths that Pan skipped.

## Import history from SQLite

Starting with version 0.13.0, Pan reads history for `pan improve` only from JSONL files. If your history is in SQLite, run the importer before you use `pan improve`. If your history is already in JSONL, you can use it directly.

[Follow the instructions for the history importer](tools/history-import/README.md).

## Guides

- For function calls, changes, and incomplete results, see [Inspect a repository](docs/inspect-a-repository.md)
- For requests through standard input and replies through standard output, see [Connect a coding agent](docs/agent-protocols.md)
- For file exclusions, cleanup previews, backups, and provider access, see [Configuration and guardrails](docs/configuration-and-guardrails.md)
- For report imports, benchmarks, and JSON formats, see [All documentation](docs/index.md)
