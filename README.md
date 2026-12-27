# Pan

Pan helps developers and coding agents find the code to read before a change. Describe a task to find related files. For a Go function, Pan can also show which functions call it and which tests use it.

Pan is strictly local, read-only, and offline. It does not contact external providers or modify target repositories.

## Install Pan

To install Pan with Homebrew, run this command.

```sh
brew install dotcommander/tap/pan
```

To build Pan from source, use Go 1.25 or later and a C toolchain. Run `just build` in the Pan repository. Use `./pan` in the examples if you build Pan from source.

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
| Render a token-budgeted code map. | `pan context map --tokens 1024` |
| Find frontend requests that a change to a backend route could affect. | `pan review http --base HEAD --client ../frontend` |
| List all CLI commands. | `pan commands` |
| Discover JSON-RPC methods for a coding agent. | `printf '{"jsonrpc":"2.0","id":1,"method":"pan/methods"}\n' \| pan agent` |

## Check a missing result

An incomplete scan can miss a file, a caller, or a test. Use `--format json` to get the scan results in JSON.

```sh
pan --format json scan overview
```

Check these fields before you decide that a file, a caller, or a test is missing.

- `analysis.limits` lists the limits that Pan reached during the scan.
- `analysis.skipped` lists the paths that Pan skipped.

## Guides

- For function calls, changes, and incomplete results, see [Inspect a repository](docs/inspect-a-repository.md)
- For JSON-RPC 2.0 sessions over standard input and output, see [Connect a coding agent](docs/agent-protocols.md)
- For configuration inspection and path exclusions, see [Configuration and guardrails](docs/configuration-and-guardrails.md)
- For benchmarks and JSON formats, see [All documentation](docs/index.md)
