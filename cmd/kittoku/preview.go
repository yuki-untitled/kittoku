package main

import "fmt"

// previewArgs は、時刻 t の静止画を幅 wd の PPM で標準出力へ書き出す ffmpeg の引数を返す。
// 縦の大きさは記録上の画素数ではなく、表示アスペクト比（iw*sar : ih）から決める。
// 1440×1080・SAR 4:3 の地デジは 16:9 になる。SAR が不明な映像では ffmpeg が sar=1 として扱う。
// 仕様: docs/spec/preview.md#現在位置のプレビュー
// 仕様: docs/spec/bugs/000_preview-aspect-ratio.md#修正方針
func previewArgs(path string, t float64, wd int) []string {
	vf := fmt.Sprintf("scale=%d:'trunc(%d*ih/(iw*sar)/2)*2',setsar=1", wd, wd)
	return []string{"-v", "error", "-ss", fmt.Sprintf("%.3f", t), "-i", path, "-an", "-sn",
		"-frames:v", "1", "-vf", vf, "-f", "image2pipe", "-vcodec", "ppm", "-"}
}

// previewFrameArgs は、PTS（90kHz の生の値）が pts のフレームを、ちょうどその 1 枚だけ取り出す ffmpeg の引数を返す。
// 少し前（seekT − 2 秒）から読み、PTS で選ぶ。キーフレーム以外のフレームも表示するため。
// 仕様: docs/spec/preview.md#フレーム単位のプレビュー
func previewFrameArgs(path string, seekT float64, pts int64, wd int) []string {
	vf := fmt.Sprintf("select='gte(pts\\,%d)',scale=%d:'trunc(%d*ih/(iw*sar)/2)*2',setsar=1", pts, wd, wd)
	return []string{"-v", "error", "-ss", fmt.Sprintf("%.3f", max(0, seekT-2)), "-copyts", "-i", path, "-an", "-sn",
		"-frames:v", "1", "-vf", vf, "-f", "image2pipe", "-vcodec", "ppm", "-"}
}
