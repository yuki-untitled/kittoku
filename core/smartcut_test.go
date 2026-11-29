package core

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// スマートカットを、ffmpeg で合成した TS（CI でも毎回動く）で確かめる。
// 合成した TS は、PCR が映像と同じ PID に載っている（実際の地デジ録画とは違う）。
// 仕様: docs/spec/smart-cut.md#受入基準

var (
	smartFxOnce sync.Once
	smartFx     string
	smartFxErr  string
)

// smartFixture は、MPEG-2・1080i 相当のインターレース（トップファースト）・open GOP（I B B P、15 枚）・16:9 の TS を作る。
func smartFixture(t *testing.T) string {
	t.Helper()
	if !ffmpegAvailable() {
		if os.Getenv("KITTOKU_REQUIRE_FFMPEG") == "1" {
			t.Fatal("ffmpeg / ffprobe が見つかりません（KITTOKU_REQUIRE_FFMPEG=1）")
		}
		t.Skip("ffmpeg / ffprobe が無いため skip")
	}
	smartFxOnce.Do(func() {
		dir, err := os.MkdirTemp("", "kittoku-smart-")
		if err != nil {
			smartFxErr = err.Error()
			return
		}
		p := filepath.Join(dir, "m2v.ts")
		out, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "testsrc2=size=720x480:rate=30000/1001",
			"-f", "lavfi", "-i", "sine=f=440:sample_rate=48000", "-t", "8",
			"-vf", "setfield=tff,setdar=16/9", "-c:v", "mpeg2video", "-flags", "+ilme+ildct", "-g", "15", "-bf", "2", "-b:v", "3M",
			"-c:a", "mp2", "-f", "mpegts", p).CombinedOutput()
		if err != nil {
			smartFxErr = err.Error() + string(out)
			return
		}
		smartFx = p
	})
	if smartFx == "" {
		t.Fatalf("テスト用 TS を作れない: %s", smartFxErr)
	}
	return smartFx
}

func countFrames(t *testing.T, path string) int {
	t.Helper()
	o, _ := exec.Command("ffprobe", "-v", "error", "-count_frames", "-select_streams", "v:0",
		"-show_entries", "stream=nb_read_frames", "-of", "csv=p=0", path).Output()
	n, _ := strconv.Atoi(strings.TrimSpace(string(o)))
	return n
}

func videoDecodeErrors(t *testing.T, path string) int {
	t.Helper()
	e, _ := exec.Command("ffmpeg", "-v", "error", "-xerror", "-i", path, "-map", "0:v", "-f", "null", "-").CombinedOutput()
	return strings.Count(string(e), "mpeg2video")
}

func TestSmartCut_Synthetic(t *testing.T) {
	path := smartFixture(t)
	info, err := Scan(path, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if info.PCRPID != info.VideoPID {
		t.Fatalf("合成した TS は PCR が映像の PID に載っているはず（PCR %d / 映像 %d）", info.PCRPID, info.VideoPID)
	}
	fr, err := LoadFrames(info)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	cases := []struct {
		name  string
		segs  [][2]int
		psize int
	}{
		{"両端がキーフレームでない", [][2]int{{20, 130}}, 0},
		{"短い区間", [][2]int{{40, 44}}, 0},
		{"192 バイトで出力", [][2]int{{20, 130}}, 192},
		{"2 区間をつなげる", [][2]int{{10, 50}, {100, 200}}, 0},
		{"末尾まで", [][2]int{{100, fr.Len()}}, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			out := filepath.Join(dir, c.name+".ts")
			res, err := SmartExport(context.Background(), info, fr, c.segs, out, c.psize, SmartOptions{FFmpeg: "ffmpeg"}, nil)
			if err != nil {
				t.Fatal(err)
			}
			want := 0
			for _, s := range c.segs {
				want += s[1] - s[0]
			}
			// 受入基準 1・3
			if n := countFrames(t, out); n != want {
				t.Errorf("フレーム数 %d、期待 %d", n, want)
			}
			if n := videoDecodeErrors(t, out); n > 0 {
				t.Errorf("映像のデコードでエラーが %d 件", n)
			}
			if res.Rebuilt == 0 {
				t.Errorf("作り直した絵が 0 枚")
			}
			oi, err := Scan(out, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			if wantPS := map[int]int{0: 188, 192: 192}[c.psize]; oi.PSize != wantPS {
				t.Errorf("パケット %d バイト、期待 %d", oi.PSize, wantPS)
			}
			// 作り直した部分の前後にも PCR が残っている（PCR が映像の PID にある録画）
			if len(oi.pcrPkt) < 4 {
				t.Errorf("PCR が %d 個しか無い", len(oi.pcrPkt))
			}
		})
	}
}

func TestSmartCut_SyntheticLosslessEnds(t *testing.T) {
	// 受入基準 7: 両端がキーフレームなら、無劣化カットと 1 バイトも違わない
	path := smartFixture(t)
	info, _ := Scan(path, nil, nil)
	fr, err := LoadFrames(info)
	if err != nil {
		t.Fatal(err)
	}
	var is []int
	for d := range fr.Disp {
		if fr.IsKey(d) {
			is = append(is, d)
		}
	}
	dir := t.TempDir()
	a, b := filepath.Join(dir, "smart.ts"), filepath.Join(dir, "plain.ts")
	res, err := SmartExport(context.Background(), info, fr, [][2]int{{is[1], is[4]}}, a, 0, SmartOptions{FFmpeg: "ffmpeg"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	Export(info, [][2]int64{{fr.Disp[is[1]].Pkt, fr.Disp[is[4]].Pkt}}, b, 0, nil, nil)
	x, _ := os.ReadFile(a)
	y, _ := os.ReadFile(b)
	if !res.Lossless || !bytes.Equal(x, y) {
		t.Error("無劣化カットと違う")
	}
}

func TestFrames_TimeAndNearest(t *testing.T) {
	path := smartFixture(t)
	info, _ := Scan(path, nil, nil)
	fr, err := LoadFrames(info)
	if err != nil {
		t.Fatal(err)
	}
	// キーフレームの時刻は、Scan のキーフレームの時刻と同じ基準
	k := 0
	for d := range fr.Disp {
		if fr.Disp[d].Type == 'I' {
			if got, want := fr.Time(d), info.Keyframes[k].T; got-want > 0.0001 || want-got > 0.0001 {
				t.Errorf("キーフレーム %d の時刻 %.4f、Scan では %.4f", k, got, want)
			}
			k++
		}
	}
	for _, d := range []int{0, 1, 17, fr.Len() - 1} {
		if got := fr.Nearest(fr.Time(d) + 0.004); got != d {
			t.Errorf("Nearest(Time(%d)) = %d", d, got)
		}
	}
	if got := fr.Nearest(fr.Time(fr.Len()) + 1); got != fr.Len() {
		t.Errorf("末尾より後は Len() になるはず: %d", got)
	}
}
