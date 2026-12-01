package main

// kittoku-cli: 画面を使わずに、まとめて・自動で切るためのコマンド（Mac・Linux 用。中身は internal/cli）。
// Windows では、kittoku.exe 自身が CLI としても動く（windows/）。
// 仕様: docs/spec/cli.md

import (
	"context"
	"os"
	"os/signal"

	"github.com/yuki-untitled/kittoku/internal/cli"
)

func main() {
	// Ctrl+C で書き出しを中止し、.part を消してから終了コード 130 で終わる。仕様: docs/spec/cli.md#終了コード
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	code := cli.Run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}
