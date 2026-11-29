package i18n

import "syscall"

var pGetUserDefaultUILanguage = syscall.NewLazyDLL("kernel32.dll").NewProc("GetUserDefaultUILanguage")

// DetectOS は OS の表示言語が日本語なら "ja"、それ以外なら "en" を返す。
// 仕様: docs/spec/i18n.md#最初に表示する言語
func DetectOS() string {
	const langJapanese = 0x11 // LANG_JAPANESE（言語 ID の下位 10 ビット）
	if id, _, _ := pGetUserDefaultUILanguage.Call(); id&0x3FF == langJapanese {
		return "ja"
	}
	return "en"
}
