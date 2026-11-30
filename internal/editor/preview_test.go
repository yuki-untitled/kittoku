package editor

import (
	"bytes"
	"fmt"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/yuki-untitled/kittoku/internal/sampletest"
)

// 仕様: docs/spec/bugs/000_preview-aspect-ratio.md#受入基準

// ppmSize は PPM（P6）のヘッダから幅と高さを読む。
func ppmSize(t *testing.T, d []byte) (int, int) {
	t.Helper()
	var magic string
	var w, h int
	if _, err := fmt.Fscan(bytes.NewReader(d), &magic, &w, &h); err != nil || magic != "P6" {
		t.Fatalf("PPM のヘッダを読めない（%d バイト）: %v", len(d), err)
	}
	return w, h
}

func needFFmpeg(t *testing.T) string {
	t.Helper()
	ff, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg が無いため skip")
	}
	return ff
}

// 表示アスペクト比が w:h のとき、幅 wd の静止画の高さ（偶数に切り捨て）
func wantHeight(wd, w, h int) int { return wd * h / w / 2 * 2 }

func TestPreviewAspectSynthetic(t *testing.T) {
	ff := needFFmpeg(t)
	dir := t.TempDir()
	cases := []struct {
		name       string
		size, sar  string
		codec      string
		darW, darH int
	}{
		{"地デジ相当 1440x1080 MPEG-2", "1440x1080", "4/3", "mpeg2video", 16, 9},
		{"AVCHD相当 1440x1080 H.264", "1440x1080", "4/3", "libx264", 16, 9},
		{"正方画素 1920x1080", "1920x1080", "1/1", "mpeg2video", 16, 9},
		{"SD 4:3 720x480", "720x480", "8/9", "mpeg2video", 4, 3},
	}
	const wd = 640
	for i, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			src := filepath.Join(dir, fmt.Sprintf("in%d.ts", i))
			gen := exec.Command(ff, "-v", "error", "-f", "lavfi", "-i", "testsrc=size="+c.size+":rate=30:duration=2",
				"-vf", "setsar="+c.sar, "-c:v", c.codec, "-g", "15", "-f", "mpegts", src)
			if out, err := gen.CombinedOutput(); err != nil {
				t.Skipf("合成映像を作れない（%s が使えない可能性）: %v %s", c.codec, err, out)
			}
			out, err := exec.Command(ff, PreviewArgs(src, 0.5, wd)...).Output()
			if err != nil {
				t.Fatalf("ffmpeg が失敗: %v", err)
			}
			w, h := ppmSize(t, out)
			if w != wd || h != wantHeight(wd, c.darW, c.darH) {
				t.Errorf("静止画が %dx%d、期待は %dx%d（%d:%d）", w, h, wd, wantHeight(wd, c.darW, c.darH), c.darW, c.darH)
			}
		})
	}
}

// 実際の録画があれば、表示 16:9 の録画のプレビューが 16:9 になることを確かめる。
// 仕様: docs/spec/sample-tests.md
func TestPreviewAspectSamples(t *testing.T) {
	ff := needFFmpeg(t)
	wide := sampletest.Filter(t, sampletest.List(t), "表示 16:9", func(s sampletest.Sample) bool {
		return strings.Contains(s.Desc.Video, "16:9")
	})
	const wd = 640
	for _, s := range wide {
		out, err := exec.Command(ff, PreviewArgs(s.Path, 1, wd)...).Output()
		if err != nil {
			t.Errorf("%s: ffmpeg が失敗: %v", s.Name, err)
			continue
		}
		if w, h := ppmSize(t, out); w != wd || h != wantHeight(wd, 16, 9) {
			t.Errorf("%s: 静止画が %dx%d、期待は 16:9", s.Name, w, h)
		}
	}
}

// キーフレームではないフレームを、ちょうどその 1 枚だけ取り出せる（シークの前後でずれない）。
// 仕様: docs/spec/preview.md#フレーム単位のプレビュー
func TestPreviewFrameExact(t *testing.T) {
	ff := needFFmpeg(t)
	dir := t.TempDir()
	src := filepath.Join(dir, "in.ts")
	if out, err := exec.Command(ff, "-v", "error", "-f", "lavfi", "-i", "testsrc2=size=320x240:rate=30000/1001:duration=6",
		"-c:v", "mpeg2video", "-g", "15", "-bf", "2", "-f", "mpegts", src).CombinedOutput(); err != nil {
		t.Skipf("合成映像を作れない: %v %s", err, out)
	}
	o, err := exec.Command("ffprobe", "-v", "error", "-select_streams", "v:0", "-show_entries", "frame=pts,pict_type", "-of", "csv=p=0", src).Output()
	if err != nil {
		t.Skip("ffprobe が無い")
	}
	var pts []int64
	var types []string
	for _, l := range strings.Split(strings.TrimSpace(string(o)), "\n") {
		f := strings.Split(l, ",")
		v, _ := strconv.ParseInt(f[0], 10, 64)
		pts = append(pts, v)
		types = append(types, f[len(f)-1])
	}
	const wd = 320
	for _, n := range []int{50, 61, 62, 100} { // B・P のフレーム（キーフレームの前後を含む）
		if types[n] == "I" {
			continue
		}
		seekT := float64(pts[n]-pts[0]) / 90000
		got, err := exec.Command(ff, PreviewFrameArgs(src, seekT, pts[n], wd)...).Output()
		if err != nil {
			t.Fatalf("フレーム %d: %v", n, err)
		}
		sel := fmt.Sprintf("select='eq(pts\\,%d)',%s,%s", pts[n], Deint, scaleFilter(wd)) // 進行の映像なので、解除は何もしない
		want, err := exec.Command(ff, "-v", "error", "-copyts", "-i", src, "-frames:v", "1", "-vf", sel, "-f", "image2pipe", "-vcodec", "ppm", "-").Output()
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("フレーム %d（%s）が、先頭からデコードしたものと違う", n, types[n])
		}
	}
}

// 再生: 映像は 29.97 枚 / 秒の決めた大きさの生の画素、音声は 48kHz ステレオで流れる。
// 仕様: docs/spec/playback.md#受入基準
func TestPlayArgs(t *testing.T) {
	ff := needFFmpeg(t)
	src := filepath.Join(t.TempDir(), "in.ts")
	if out, err := exec.Command(ff, "-v", "error", "-f", "lavfi", "-i", "testsrc2=size=720x480:rate=30000/1001",
		"-f", "lavfi", "-i", "sine=f=440:sample_rate=48000", "-t", "4", "-c:v", "mpeg2video", "-c:a", "mp2", "-f", "mpegts", src).CombinedOutput(); err != nil {
		t.Skipf("合成映像を作れない: %v %s", err, out)
	}
	v, err := exec.Command(ff, PlayVideoArgs(src, 1, 320, 180)...).Output()
	if err != nil {
		t.Fatal(err)
	}
	frames := len(v) / (320 * 180 * 3)
	if len(v)%(320*180*3) != 0 || frames < 85 || frames > 95 { // 3 秒 × 29.97
		t.Errorf("映像 %d バイト（%d 枚）", len(v), frames)
	}
	a, err := exec.Command(ff, PlayAudioArgs(src, 1)...).Output()
	if err != nil {
		t.Fatal(err)
	}
	if sec := float64(len(a)) / (PlayAudioRate * 2 * 4); sec < 2.9 || sec > 3.1 {
		t.Errorf("音声 %.2f 秒", sec)
	}
}
