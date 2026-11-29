//go:build !windows

package i18n

import (
	"os"
	"strings"
)

// DetectOS は、環境変数 LC_ALL・LC_MESSAGES・LANG の順に見て、最初に設定されているものが
// "ja" で始まれば "ja"、それ以外なら "en" を返す。
// 仕様: docs/spec/cli.md#共通の指定
func DetectOS() string {
	for _, k := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		if v := os.Getenv(k); v != "" {
			if strings.HasPrefix(v, "ja") {
				return "ja"
			}
			return "en"
		}
	}
	return "en"
}
