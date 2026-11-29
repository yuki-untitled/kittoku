package editor

import "fmt"

// Deint は、インターレースの印が付いたフレームだけを、縞模様が出ないように 1 枚にする（プログレッシブはそのまま）。
// 仕様: docs/spec/preview.md#現在位置のプレビュー
const Deint = "bwdif=mode=send_frame:deint=interlaced"

// scaleFilter は、幅 wd、縦は表示アスペクト比（iw*sar : ih）から決める大きさに直す。
// 1440×1080・SAR 4:3 の地デジは 16:9 になる。SAR が不明な映像では ffmpeg が sar=1 として扱う。
// 仕様: docs/spec/bugs/000_preview-aspect-ratio.md#修正方針
func scaleFilter(wd int) string {
	return fmt.Sprintf("scale=%d:'trunc(%d*ih/(iw*sar)/2)*2',setsar=1", wd, wd)
}

// PreviewArgs は、時刻 t の静止画を幅 wd の PPM で標準出力へ書き出す ffmpeg の引数を返す。
// 仕様: docs/spec/preview.md#現在位置のプレビュー
func PreviewArgs(path string, t float64, wd int) []string {
	return []string{"-v", "error", "-ss", fmt.Sprintf("%.3f", t), "-i", path, "-an", "-sn",
		"-frames:v", "1", "-vf", Deint + "," + scaleFilter(wd), "-f", "image2pipe", "-vcodec", "ppm", "-"}
}

// PreviewFrameArgs は、PTS（90kHz の生の値）が pts のフレームを、ちょうどその 1 枚だけ取り出す ffmpeg の引数を返す。
// 少し前（seekT − 2 秒）から読み、PTS で選ぶ。キーフレーム以外のフレームも表示するため。
// インターレース解除は前後のフィールドを使うので、選ぶ前に行う。解除すると PTS の時間の単位が変わるため、秒（t）で選ぶ
// （フレームの間隔より十分短い 2ms だけ手前から）。
// 仕様: docs/spec/preview.md#フレーム単位のプレビュー
func PreviewFrameArgs(path string, seekT float64, pts int64, wd int) []string {
	vf := fmt.Sprintf("%s,select='gte(t\\,%.6f)',%s", Deint, float64(pts)/90000-0.002, scaleFilter(wd))
	return []string{"-v", "error", "-ss", fmt.Sprintf("%.3f", max(0, seekT-2)), "-copyts", "-i", path, "-an", "-sn",
		"-frames:v", "1", "-vf", vf, "-f", "image2pipe", "-vcodec", "ppm", "-"}
}

// StripSide は、一覧の幅 width・枠の高さ height・映像の縦横比 aspect（幅 / 高さ）・枠の間隔 gap のとき、
// 現在位置の片側に並べる枚数（幅に入る最大の奇数の枚数になるように。1 以上）。
// 仕様: docs/spec/preview.md#サムネイル一覧
func StripSide(width, height, aspect, gap float64) int {
	cw := height * aspect
	if cw <= 0 {
		return 1
	}
	n := int((width + gap) / (cw + gap))
	return max(1, (n-1)/2)
}

// ThumbStrip は、サムネイル一覧に並べる位置（左から 2*side+1 個、空の枠は -1）。
// 中央は現在位置 cur（末尾 cur == end でもそのまま。絵は最後のフレームを出す）。左右には、prev / next でたどったキーフレームを並べる。
// prev(i) は i より前のキーフレーム（無ければ -1）、next(i) は i より後のキーフレーム（無ければ -1 か end 以上）。
// 仕様: docs/spec/preview.md#サムネイル一覧
func ThumbStrip(cur, end, side int, prev, next func(int) int) []int {
	out := make([]int, 2*side+1)
	for i := range out {
		out[i] = -1
	}
	if end <= 0 {
		return out
	}
	out[side] = cur
	for i, p := side-1, cur; i >= 0; i-- {
		if p = prev(p); p < 0 {
			break
		}
		out[i] = p
	}
	for i, p := side+1, cur; i < len(out) && cur < end; i++ {
		if p = next(p); p < 0 || p >= end {
			break
		}
		out[i] = p
	}
	return out
}
