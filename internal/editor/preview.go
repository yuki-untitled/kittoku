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

// Slide は、再生中のサムネイル一覧を、再生の時刻に合わせて横に滑らかに流すための情報。
// Pos を Frac(t) 枠ぶん左へずらして描き、空いた右端に After を描く。Frac が 1 になる時刻（T1）で
// 一覧が 1 つ進み、Frac は 0 に戻るので、つなぎ目なく流れる。
// 仕様: docs/spec/playback.md#再生と停止
type Slide struct {
	Pos    []int   // 並べる位置（ThumbStrip と同じ。中央は再生している時刻の直前のキーフレーム）
	After  int     // 右端の次の位置（右から入ってくる 1 枚。無ければ -1）
	T0, T1 float64 // 中央のキーフレームの時刻と、その次のキーフレームの時刻
}

// SlideStrip は、中央を c にしたときの Slide。
func SlideStrip(c, end, side int, prev, next func(int) int, posT func(int) float64) Slide {
	sl := Slide{Pos: ThumbStrip(c, end, side, prev, next), After: -1}
	if last := sl.Pos[len(sl.Pos)-1]; last >= 0 {
		if n := next(last); n >= 0 && n < end {
			sl.After = n
		}
	}
	sl.T0, sl.T1 = posT(c), posT(c)
	if c < end {
		sl.T1 = posT(min(max(next(c), c+1), end))
	}
	return sl
}

// Frac は、時刻 t で一覧を左へずらす量（枠 1 つ分を 1 とする。0〜1）。
func (sl Slide) Frac(t float64) float64 {
	if sl.T1 <= sl.T0 {
		return 0
	}
	return min(max((t-sl.T0)/(sl.T1-sl.T0), 0), 1)
}

// PlayFPS は、再生で取り出す映像のフレームレート（地デジのインターレース解除後と同じ 29.97）。
// 一定の速さで取り出すことで、k 枚目の時刻を「始めの時刻 + k / PlayFPS」と決められる。
const PlayFPS = 30000.0 / 1001

// PlayVideoArgs は、時刻 t から、幅 wd・高さ ht の RGB の生の映像を標準出力へ流し続ける ffmpeg の引数。
// 仕様: docs/spec/playback.md#再生と停止
func PlayVideoArgs(path string, t float64, wd, ht int) []string {
	vf := fmt.Sprintf("%s,fps=30000/1001,scale=%d:%d,setsar=1", Deint, wd, ht)
	return []string{"-v", "error", "-ss", fmt.Sprintf("%.3f", t), "-i", path, "-map", "0:v:0", "-an", "-sn", "-dn",
		"-vf", vf, "-f", "rawvideo", "-pix_fmt", "rgb24", "-"}
}

// PlayAudioRate は、再生で取り出す音声の標本化周波数。
const PlayAudioRate = 48000

// PlayAudioArgs は、時刻 t から、最初の音声（主音声）を 48kHz・ステレオ・32 ビット浮動小数（左右交互）で標準出力へ流し続ける ffmpeg の引数。
func PlayAudioArgs(path string, t float64) []string {
	return []string{"-v", "error", "-ss", fmt.Sprintf("%.3f", t), "-i", path, "-map", "0:a:0", "-vn", "-sn", "-dn",
		"-ac", "2", "-ar", fmt.Sprint(PlayAudioRate), "-f", "f32le", "-"}
}
