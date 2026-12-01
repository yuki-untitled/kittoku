//go:build embedffmpeg

package main

import _ "embed"

// ffmpegGz は、内包した ffmpeg.exe（gzip で圧縮したもの）。tools/package.sh が置く（リポジトリには入れない）。
//
//go:embed ffmpeg.exe.gz
var ffmpegGz []byte
