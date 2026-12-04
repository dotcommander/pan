# Pan

Pan helps developers and coding agents find the code to read before making a change. Describe a task to find relevant files, or name a Go function to see its callers and the tests that exercise it.

## Install

```sh
brew install dotcommander/tap/pan
```

To build from a Pan checkout, run `just build` with Go 1.26 or newer and a C toolchain. Use `./pan` in place of `pan` in the examples below.

**Upgrading from SQLite-only improve history?** Starting with Pan v0.13.0, the runtime reads JSONL only. Use the [standalone history importer](tools/history-import/README.md) before running improve commands against a legacy SQLite ledger. An existing JSONL ledger needs no migration.

## Try it in your repository

```sh
pan context brief "how is configuration loaded?"
```

Replace the question with your own task. Start with the files Pan selects. If you already know which Go function you plan to change, give Pan its name and your intent. Replace `LoadConfig` with a function from your checkout.

```sh
pan review trace LoadConfig --intent "change how missing config files are handled"
```

The trace points to a caller and a relevant test when Pan can find them. Open the cited lines. When the trace shows a test command, run it from the directory marked `From`. [Try a worked example in Pan’s own source](docs/inspect-a-repository.md#trace-a-function-before-editing).

## Other useful commands

| What do you want to know? | Command |
| --- | --- |
| How many files did Pan see, and in which languages? | `pan scan overview` |
| Where are the architectural boundaries? | `pan scan structure` |
| Can I browse a map of the code offline? | `pan context map --map-format html --output map.html` |
| Which frontend requests might a backend route change affect? | `pan review http --base HEAD --client ../frontend` |
| How can my agent query Pan? | `pan agent schema` |

Inside a Git checkout, Pan uses the repository root by default. Use `--repo PATH` to choose a different directory, or `--format json` for structured output. If a result seems to be missing, check what Pan inspected.

```sh
pan --format json scan overview
```

In the `analysis` object, `limits` lists bounds the scan hit and `skipped` lists paths it left out. Check these before concluding a caller, file, or test is absent.

## Guides

- [Inspect a repository](docs/inspect-a-repository.md) for call tracing, change review, and working with incomplete results.
- [Connect a coding agent](docs/agent-protocols.md) for a first request over standard input and output.
- [Configuration and guardrails](docs/configuration-and-guardrails.md) for capture exclusions, cleanup previews, backups, and provider access.
- [All documentation](docs/index.md) for report imports, benchmarks, and JSON formats.
