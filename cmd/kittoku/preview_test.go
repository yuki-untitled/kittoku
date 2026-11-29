package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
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
			out, err := exec.Command(ff, previewArgs(src, 0.5, wd)...).Output()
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

// 実際の録画（samples/clips）があれば、地デジ録画が 16:9 になることを確かめる。
func TestPreviewAspectSamples(t *testing.T) {
	ff := needFFmpeg(t)
	files, _ := filepath.Glob(filepath.Join("..", "..", "samples", "clips", "*.ts"))
	if dir := os.Getenv("KITTOKU_SAMPLES"); dir != "" {
		files, _ = filepath.Glob(filepath.Join(dir, "clips", "*.ts"))
	}
	if len(files) == 0 {
		t.Skip("実際の録画のサンプルが無いため skip")
	}
	const wd = 640
	for _, f := range files {
		out, err := exec.Command(ff, previewArgs(f, 1, wd)...).Output()
		if err != nil {
			t.Errorf("%s: ffmpeg が失敗: %v", filepath.Base(f), err)
			continue
		}
		if w, h := ppmSize(t, out); w != wd || h != wantHeight(wd, 16, 9) {
			t.Errorf("%s: 静止画が %dx%d、期待は 16:9", filepath.Base(f), w, h)
		}
	}
}
