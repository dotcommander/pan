# Agent protocols

Pan offers two local interfaces over standard input and output. Both use one JSON object per line. Run `pan agent schema` to see the supported operations, parameters, and errors for the installed version.

| Interface | Use it for |
| --- | --- |
| `pan agent stdio` | Sequential `hello`, `scan`, `query`, `context`, `feedback`, and `report` requests. |
| `pan agent serve` | JSON-RPC 2.0 calls for maps, symbols, file context, review traces, and snapshot status. |

## Start a JSONL session

From the repository you want to inspect, send a single request.

```sh
printf '%s\n' '{"schema":"pan.agent/v1","id":"h1","op":"hello"}' | pan agent stdio
```

The response echoes `h1` and returns the available operations in `result`. For an ongoing session, keep stdin open, send one request per line with a new ID, and read its response from stdout. To record feedback locally, start the session with `--outcomes PATH`.

## Find a caller and test before editing

Send `review/trace` to the JSON-RPC service with a Go function or method name. In this example, replace the checkout paths and function name with your own.

```sh
printf '%s\n' '{"jsonrpc":"2.0","id":1,"method":"review/trace","params":{"selector":"ProcessPayment","intent":"change the function signature"}}' |
  pan --repo ./payments agent serve --client ./checkout-web
```

The response includes the target, the first caller and test Pan could trace, and coverage limits. An optional `intent` (up to 512 UTF-8 bytes after trimming) requests a test recommendation. When Pan can identify the package, the recommendation includes a command to run. Supply `--client PATH` at startup for each JS/TS checkout you want to include in the HTTP trace. Omit the flag to trace Go code alone.

## Check evidence freshness on the service

```json
{"jsonrpc":"2.0","id":2,"method":"snapshot/status"}
```

Use `snapshot_id` to identify the snapshot and `verified_at` to see when Pan last checked its freshness. The response also identifies its source, rebuild count, limits, and skipped-path count.

## Limits and failures

Both protocols cap request lines at 1 MiB and operations at 90 seconds. A request timeout returns an error and leaves the session open. For a JSONL `unsupported_schema` error, check the request's `schema`. For JSON-RPC `-32601`, check the method name against `pan agent schema`.
