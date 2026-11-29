package core

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

// FindFFmpeg は ffmpeg を、アプリに同梱されたもの → PATH → OS ごとの一般的なインストール先の順に探す。
// 見つからなければ "" を返す。
// 仕様: docs/spec/preview.md#ffmpeg
// 仕様: docs/spec/smart-cut.md#ffmpeg
func FindFFmpeg() string {
	name := "ffmpeg"
	if runtime.GOOS == "windows" {
		name = "ffmpeg.exe"
	}
	var dirs []string
	if exe, err := os.Executable(); err == nil {
		d := filepath.Dir(exe)
		dirs = append(dirs, d, filepath.Join(d, "ffmpeg"), filepath.Join(d, "..", "Resources")) // Mac の .app は Contents/Resources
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
