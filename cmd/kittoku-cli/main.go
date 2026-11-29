package main

import (
	"context"
	"os"
	"os/signal"
)

// 仕様: docs/spec/cli.md
func main() {
	// Ctrl+C で書き出しを中止し、.part を消してから終了コード 130 で終わる。仕様: docs/spec/cli.md#終了コード
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	code := run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}
