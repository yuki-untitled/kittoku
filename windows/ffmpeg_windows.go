package main

// 内包した ffmpeg（Windows 版）: kittoku.exe の中に圧縮して入れた ffmpeg を、初めて使うときに
// 利用者のフォルダ（%LOCALAPPDATA%\kittoku）へ一度だけ取り出して使う。2 回目からは取り出したものを使う。
// 配布パッケージを作るときだけ入れる（tools/package.sh が ffmpeg.exe.gz を置いて -tags embedffmpeg でビルドする）。
// 仕様: docs/spec/release.md#windows-版

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// bundledFFmpeg は、内包した ffmpeg を取り出して、その場所を返す（内包していない・取り出せなければ ""）。
func bundledFFmpeg() string {
	if len(ffmpegGz) == 0 {
		return ""
	}
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		var err error
		if base, err = os.UserCacheDir(); err != nil {
			return ""
		}
	}
	dir := filepath.Join(base, "kittoku")
	sum := sha256.Sum256(ffmpegGz)
	name := "ffmpeg-" + hex.EncodeToString(sum[:6]) + ".exe" // 中身が変われば別の名前（版を上げたときに取り出し直す）
	path := filepath.Join(dir, name)
	if st, err := os.Stat(path); err == nil && st.Size() > 0 {
		return path
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return ""
	}
	zr, err := gzip.NewReader(bytes.NewReader(ffmpegGz))
	if err != nil {
		return ""
	}
	tmp, err := os.CreateTemp(dir, "ffmpeg-*.part")
	if err != nil {
		return ""
	}
	_, err = io.Copy(tmp, zr)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil || os.Rename(tmp.Name(), path) != nil {
		os.Remove(tmp.Name())
		return ""
	}
	// 前の版の kittoku が取り出した ffmpeg は消す
	if old, _ := filepath.Glob(filepath.Join(dir, "ffmpeg-*.exe")); len(old) > 0 {
		for _, o := range old {
			if !strings.EqualFold(filepath.Base(o), name) {
				os.Remove(o)
			}
		}
	}
	return path
}
