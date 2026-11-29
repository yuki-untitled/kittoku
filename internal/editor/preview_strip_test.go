package editor

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/yuki-untitled/kittoku/internal/sampletest"
)

// 仕様: docs/spec/preview.md#サムネイル一覧

// キーフレームが 0, 10, 20, …, 90 にあり、末尾が 100 のファイル（スマートカットのときの並べ方）。
func stripKeys() (prev, next func(int) int) {
	prev = func(i int) int {
		if i <= 0 {
			return -1
		}
		return (i - 1) / 10 * 10
	}
	next = func(i int) int { return (i/10 + 1) * 10 }
	return
}

func TestThumbStrip(t *testing.T) {
	prev, next := stripKeys()
	cases := []struct {
		name string
		cur  int
		want []int
	}{
		// 受入基準 5: 現在位置を中心に 7 枚
		{"キーフレームの上", 40, []int{10, 20, 30, 40, 50, 60, 70}},
		// スマートカット: 中央は現在のフレーム、左右はキーフレーム
		{"キーフレームの間", 43, []int{20, 30, 40, 43, 50, 60, 70}},
		// 受入基準 7: 先頭では前側が空
		{"先頭", 0, []int{-1, -1, -1, 0, 10, 20, 30}},
		{"先頭の近く", 12, []int{-1, 0, 10, 12, 20, 30, 40}},
		// 末尾では、中央は末尾（絵は最後のフレーム）、後ろ側は空
		{"最後のキーフレームの後", 95, []int{70, 80, 90, 95, -1, -1, -1}},
		{"末尾", 100, []int{70, 80, 90, 100, -1, -1, -1}},
	}
	for _, c := range cases {
		if got := ThumbStrip(c.cur, 100, prev, next); !slices.Equal(got, c.want) {
			t.Errorf("%s（%d）: %v、期待 %v", c.name, c.cur, got, c.want)
		}
	}
	// 受入基準 6: 右端をクリックすると、3 つ後のキーフレームが中心になる
	s := ThumbStrip(40, 100, prev, next)
	if s2 := ThumbStrip(s[len(s)-1], 100, prev, next); s2[StripSide] != 70 || s2[0] != 40 {
		t.Errorf("右端をクリックしたあと %v", s2)
	}
	if got := ThumbStrip(0, 0, prev, next); !slices.Equal(got, []int{-1, -1, -1, -1, -1, -1, -1}) {
		t.Errorf("空のファイル: %v", got)
	}
}

// combing は、PPM の静止画の縞模様の量（上下の両隣より、そろって明るい / 暗い画素の数）。
func combing(t *testing.T, d []byte) int {
	t.Helper()
	w, h := ppmSize(t, d)
	px := d[len(d)-w*h*3:]
	y := func(x, r int) int { i := (r*w + x) * 3; return (int(px[i])*2 + int(px[i+1])*5 + int(px[i+2])) / 8 }
	n := 0
	for r := 1; r < h-1; r++ {
		for x := 0; x < w; x++ {
			a, b, c := y(x, r-1), y(x, r), y(x, r+1)
			if (b-a)*(b-c) > 40*40 {
				n++
			}
		}
	}
	return n
}

// noDeint は、引数からインターレース解除を外したもの（比べるため）。
func noDeint(args []string) []string {
	out := slices.Clone(args)
	for i, a := range out {
		out[i] = strings.Replace(a, Deint+",", "", 1)
	}
	return out
}

// 受入基準 4: 動きの多いインターレースの映像で、プレビューに横縞が出ない。
// 仕様: docs/spec/preview.md#受入基準
func TestPreviewDeinterlaceSynthetic(t *testing.T) {
	ff := needFFmpeg(t)
	src := filepath.Join(t.TempDir(), "i.ts")
	// 白い棒が 1 フィールドごとに 12 画素ずつ動く、トップフィールドファーストの 480i
	gen := exec.Command(ff, "-v", "error", "-f", "lavfi", "-i", "color=c=black:s=720x480:r=60000/1001:d=3",
		"-f", "lavfi", "-i", "color=c=white:s=100x320:r=60000/1001:d=3", "-filter_complex",
		"[0][1]overlay=x='mod(t*720\\,600)':y=80,tinterlace=mode=interleave_top,setfield=tff",
		"-c:v", "mpeg2video", "-flags", "+ilme+ildct", "-b:v", "8M", "-f", "mpegts", src)
	if out, err := gen.CombinedOutput(); err != nil {
		t.Skipf("合成映像を作れない: %v %s", err, out)
	}
	const wd = 720 // 縦を縮めない（縮めると縞がぼける）
	for _, tc := range []struct {
		name string
		args []string
	}{
		{"キーフレーム", PreviewArgs(src, 1, wd)},
		{"フレーム単位", PreviewFrameArgs(src, 1.5, int64(1.5*90000)+3003+fixturePTS0(t, src), wd)},
	} {
		raw, err1 := exec.Command(ff, noDeint(tc.args)...).Output()
		got, err2 := exec.Command(ff, tc.args...).Output()
		if err1 != nil || err2 != nil {
			t.Fatalf("%s: ffmpeg が失敗: %v %v", tc.name, err1, err2)
		}
		cr, cg := combing(t, raw), combing(t, got)
		if cr < 2000 { // 棒の左右の縁（320 行 × 12 画素 × 2）
			t.Fatalf("%s: 解除しない静止画に縞が無い（%d）。合成映像が想定と違う", tc.name, cr)
		}
		if cg*20 > cr {
			t.Errorf("%s: 縞が残っている（解除前 %d → 後 %d）", tc.name, cr, cg)
		}
	}
}

// 実際の 1080i の録画でも、縞が減る。動きのある場面を拾うため、いくつかの位置で合計する。
// 細かい模様（葉・格子柄の服など）も縞と同じに数えるため、動きがはっきりある（解除前の数が多い）録画だけで、半分以下になることを確かめる。
// 縞が消えることの厳密な確認は、合成した映像（TestPreviewDeinterlaceSynthetic）で行う。
func TestPreviewDeinterlaceSamples(t *testing.T) {
	ff := needFFmpeg(t)
	ss := sampletest.Filter(t, sampletest.List(t), "1080i", func(s sampletest.Sample) bool {
		return strings.Contains(s.Desc.Video, "1080i")
	})
	for _, s := range ss {
		var cr, cg int
		for _, at := range []float64{5, 20, 40, 60} {
			args := PreviewArgs(s.Path, at, 1920) // 縦 1080 のまま（縮めると縞がぼける）
			raw, err1 := exec.Command(ff, noDeint(args)...).Output()
			got, err2 := exec.Command(ff, args...).Output()
			if err1 != nil || err2 != nil || len(raw) == 0 || len(got) == 0 {
				continue // 短い切れ端
			}
			cr += combing(t, raw)
			cg += combing(t, got)
		}
		t.Logf("%s: 縞 %d → %d", s.Name, cr, cg)
		if cr > 20000 && cg*2 > cr {
			t.Errorf("%s: 縞が残っている（解除前 %d → 後 %d）", s.Name, cr, cg)
		}
	}
}

// fixturePTS0 は、映像の最初のフレームの PTS。
func fixturePTS0(t *testing.T, path string) int64 {
	t.Helper()
	o, err := exec.Command("ffprobe", "-v", "error", "-select_streams", "v:0", "-read_intervals", "%+#1", "-show_entries", "frame=pts", "-of", "csv=p=0", path).Output()
	if err != nil {
		t.Skip("ffprobe が無い")
	}
	var v int64
	fmt.Sscan(strings.TrimSpace(strings.Split(string(o), "\n")[0]), &v)
	return v
}
