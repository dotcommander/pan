# Legacy history importer

Build the standalone tool from this directory with `GOWORK=off go build -o pan-history-import .`.
Run `./pan-history-import --sqlite /path/to/history.sqlite --jsonl /path/to/history.jsonl`.

The source opens read-only. Rows are converted in `jsonl_index` order and validated
before a private JSONL file is published atomically. The destination must be absent.
An existing JSONL file, including an empty file, is authoritative and causes an error.
Pan runtime loads and appends use JSONL exclusively. Keep the source database as
recovery evidence until the imported ledger has been checked.
