//go:build !embedffmpeg

package main

// ffmpegGz は、開発中のビルドでは空（ffmpeg を内包しない。同じフォルダや PATH の ffmpeg を使う）。
var ffmpegGz []byte
