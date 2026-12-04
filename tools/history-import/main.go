// pan-history-import converts an explicitly selected legacy ledger to JSONL.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/alecthomas/kong"
)

type command struct {
	SQLite string `name:"sqlite" required:"" help:"Legacy SQLite ledger to read."`
	JSONL  string `required:"" help:"New JSONL ledger to publish exclusively."`
}

func main() {
	var cmd command
	parser := kong.Parse(&cmd)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := convert(ctx, cmd.SQLite, cmd.JSONL); err != nil {
		parser.FatalIfErrorf(err)
	}
	fmt.Fprintln(os.Stdout, cmd.JSONL)
}
