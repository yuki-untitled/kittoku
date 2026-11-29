//go:build !windows

package main

import (
	"fmt"
	"os"

	"github.com/yuki-untitled/kittoku/i18n"
)

// Windows 以外では GUI を作らない（Mac 版は SwiftUI で別に作る）。コマンドラインでは kittoku-cli を使う。
// 仕様: docs/spec/cli.md#制約・関連機能
func main() {
	i18n.SetLang(i18n.DetectOS())
	fmt.Fprintln(os.Stderr, i18n.T("gui.unsupported_os"))
	os.Exit(2)
}
