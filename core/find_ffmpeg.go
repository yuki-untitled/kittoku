package core

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// Bundled は、アプリの中に入れた ffmpeg を使える形にして、その場所を返す（無ければ ""）。
// Windows の kittoku.exe は ffmpeg を内包していて、初めて使うときに取り出す（windows/ffmpeg_windows.go）。
var Bundled func() string

// FindFFmpeg は ffmpeg を、アプリに内包・同梱されたもの → PATH → OS ごとの一般的なインストール先の順に探す。
// 見つからなければ "" を返す。
// 仕様: docs/spec/preview.md#ffmpeg
// 仕様: docs/spec/smart-cut.md#ffmpeg
func FindFFmpeg() string {
	if Bundled != nil {
		if p := Bundled(); p != "" {
			return p
		}
	}
	name := "ffmpeg"
	if runtime.GOOS == "windows" {
		name = "ffmpeg.exe"
	}
	var dirs []string
	if exe, err := os.Executable(); err == nil {
		d := filepath.Dir(exe)
		dirs = append(dirs, d, filepath.Join(d, "ffmpeg"), filepath.Join(d, "..", "Resources")) // Mac の .app は Contents/Resources
		if runtime.GOOS == "darwin" {
			// Mac 版の配布では、kittoku-cli は kittoku.app の外に置く。並べて置いた（またはアプリケーション
			// フォルダに入れた）kittoku.app の中の ffmpeg を使う。仕様: docs/spec/release.md#mac-版
			dirs = append(dirs, filepath.Join(d, "kittoku.app", "Contents", "MacOS"), "/Applications/kittoku.app/Contents/MacOS")
		}
	}
	for _, d := range dirs {
		if p := filepath.Join(d, name); isFile(p) {
			return p
		}
	}
	if p, err := exec.LookPath("ffmpeg"); err == nil {
		return p
	}
	var common []string
	switch runtime.GOOS {
	case "windows":
		common = []string{`C:\ffmpeg\bin`, filepath.Join(os.Getenv("ProgramFiles"), "ffmpeg", "bin")}
	case "darwin":
		common = []string{"/opt/homebrew/bin", "/usr/local/bin"}
	default:
		common = []string{"/usr/bin", "/usr/local/bin"}
	}
	for _, d := range common {
		if p := filepath.Join(d, name); isFile(p) {
			return p
		}
	}
	return ""
}

func isFile(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

// LastLine は、ffmpeg の標準エラーの最後の行（失敗の理由が書かれていることが多い）。
func LastLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.LastIndexByte(s, '\n'); i >= 0 {
		return s[i+1:]
	}
	return s
}
