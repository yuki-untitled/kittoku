package convert

import (
	"context"
	"errors"
	"github.com/yuki-untitled/kittoku/core"
	"github.com/yuki-untitled/kittoku/internal/testts"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/yuki-untitled/kittoku/i18n"
)

// 仕様: docs/spec/convert.md#受入基準

func TestParseProbe(t *testing.T) {
	s := `  Duration: 00:01:30.35, start: 66495.157489, bitrate: 16357 kb/s
  Stream #0:0[0x111]: Video: mpeg2video (Main) ([2][0][0][0] / 0x0002), yuv420p(tv, bt709, top first), 1440x1080 [SAR 4:3 DAR 16:9], 29.97 fps
  Stream #0:1[0x112]: Audio: aac (LC) ([15][0][0][0] / 0x000F), 48000 Hz, stereo, fltp, 190 kb/s
  Stream #0:2[0x113]: Audio: mp2 ([3][0][0][0] / 0x0003), 48000 Hz, stereo
  Stream #0:3[0x114]: Subtitle: arib_caption (Profile A) ([6][0][0][0] / 0x0006)
  Stream #0:4[0x115]: Data: bin_data ([6][0][0][0] / 0x0006)`
	si, err := parseProbe(s)
	if err != nil {
		t.Fatal(err)
	}
	if si.Start != 66495.157489 || !si.Interlaced || len(si.Audio) != 2 || si.Audio[1] != "mp2" || !si.Captions || !si.DataBcast {
		t.Errorf("読み取りが違う: %+v", si)
	}
	if si.audioCopyable() {
		t.Error("MP2 を含むのに、そのまま入れられると判断した")
	}
	if !si.LosesData() {
		t.Error("字幕があるのに、失われるものが無いと判断した")
	}
}

type probeOut map[string]string

func probeStreams(t *testing.T, path, sel string) []probeOut {
	t.Helper()
	o, err := exec.Command("ffprobe", "-v", "error", "-select_streams", sel, "-show_entries",
		"stream=codec_name,width,height,field_order,avg_frame_rate,display_aspect_ratio,sample_aspect_ratio", "-of", "default=nw=1", path).Output()
	if err != nil {
		t.Fatalf("ffprobe: %v", err)
	}
	var out []probeOut
	for _, l := range strings.Split(string(o), "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(l), "=")
		if !ok {
			continue
		}
		if k == "codec_name" {
			out = append(out, probeOut{})
		}
		out[len(out)-1][k] = v
	}
	return out
}

func probeDuration(t *testing.T, path string) float64 {
	t.Helper()
	o, _ := exec.Command("ffprobe", "-v", "error", "-show_entries", "format=duration", "-of", "csv=p=0", path).Output()
	d, _ := strconv.ParseFloat(strings.TrimSpace(string(o)), 64)
	return d
}

func TestConvert_TranscodeH264(t *testing.T) {
	// 受入基準 6・7: 16:9・プログレッシブ（59.94fps）。MP2 の音声は AAC に
	path := testts.SmartFixture(t)
	info, _ := core.Scan(path, nil, nil)
	out := filepath.Join(t.TempDir(), "out.mp4")
	var last float64
	_, err := Convert(context.Background(), info, []core.TimeRange{{Start: 1, End: 4}}, out, ConvertOptions{FFmpeg: "ffmpeg"}, func(p float64) { last = p })
	if err != nil {
		t.Fatal(err)
	}
	v := probeStreams(t, out, "v")
	if len(v) != 1 || v[0]["codec_name"] != "h264" || v[0]["field_order"] != "progressive" || v[0]["avg_frame_rate"] != "60000/1001" {
		t.Errorf("映像 %+v", v)
	}
	if w, _ := strconv.Atoi(v[0]["width"]); w*9 < 16*480-20 || w*9 > 16*480+20 {
		t.Errorf("16:9 になっていない（%sx%s）", v[0]["width"], v[0]["height"])
	}
	if a := probeStreams(t, out, "a"); len(a) != 1 || a[0]["codec_name"] != "aac" {
		t.Errorf("音声 %+v", a)
	}
	if d := probeDuration(t, out); math.Abs(d-3) > 0.1 {
		t.Errorf("長さ %.3f 秒、期待 3 秒", d)
	}
	if last != 1 {
		t.Errorf("進み具合の最後が %.2f", last)
	}
}

func TestConvert_TwoAudioAndJoin(t *testing.T) {
	// 受入基準 4: 音声が 2 本あれば、出力にも 2 本。区間をつなげる
	fx := testts.Fixtures(t)
	info, _ := core.Scan(fx.MPEG2, nil, nil)
	out := filepath.Join(t.TempDir(), "out.mp4")
	if _, err := Convert(context.Background(), info, []core.TimeRange{{Start: 0.5, End: 1.5}, {Start: 3, End: 4.5}}, out, ConvertOptions{FFmpeg: "ffmpeg", Codec: "hevc", Quality: "small"}, nil); err != nil {
		t.Fatal(err)
	}
	if a := probeStreams(t, out, "a"); len(a) != 2 {
		t.Errorf("音声が %d 本", len(a))
	}
	if v := probeStreams(t, out, "v"); len(v) != 1 || v[0]["codec_name"] != "hevc" {
		t.Errorf("映像 %+v", v)
	}
	if d := probeDuration(t, out); math.Abs(d-2.5) > 0.15 {
		t.Errorf("長さ %.3f 秒、期待 2.5 秒", d)
	}
}

func TestConvert_RemuxMPEG2Refused(t *testing.T) {
	// 受入基準 2: MPEG-2 は入れ替えできない
	path := testts.SmartFixture(t)
	info, _ := core.Scan(path, nil, nil)
	_, err := Convert(context.Background(), info, []core.TimeRange{{Start: 1, End: 2}}, filepath.Join(t.TempDir(), "x.mp4"), ConvertOptions{FFmpeg: "ffmpeg", Remux: true}, nil)
	var ie *i18n.Error
	if !errors.As(err, &ie) || ie.Key != "err.remux_codec" {
		t.Errorf("エラー %v", err)
	}
}

func TestConvert_RemuxH264Lossless(t *testing.T) {
	// 受入基準 1: 入れ替えた映像は、同じ区間を TS で書き出したものと、フレームの数も中身も同じ
	fx := testts.Fixtures(t)
	info, _ := core.Scan(fx.H264M2TS, nil, nil)
	dir := t.TempDir()
	out := filepath.Join(dir, "out.mp4")
	r := core.TimeRange{Start: 1.2, End: 4.1}
	if _, err := Convert(context.Background(), info, []core.TimeRange{r}, out, ConvertOptions{FFmpeg: "ffmpeg", Remux: true}, nil); err != nil {
		t.Fatal(err)
	}
	ts := filepath.Join(dir, "ref.ts")
	s, e := core.SnapRange(info, r.Start, r.End)
	core.Export(info, [][2]int64{{s, e}}, ts, 0, nil, nil)
	md5 := func(p string) string {
		o, err := exec.Command("ffmpeg", "-v", "error", "-i", p, "-map", "0:v", "-f", "framemd5", "-").Output()
		if err != nil {
			t.Fatal(err)
		}
		var lines []string
		for _, l := range strings.Split(string(o), "\n") {
			if l != "" && !strings.HasPrefix(l, "#") {
				f := strings.Split(l, ",")
				lines = append(lines, strings.TrimSpace(f[len(f)-1]))
			}
		}
		return strings.Join(lines, "\n")
	}
	if a, b := md5(out), md5(ts); a != b || a == "" {
		t.Errorf("入れ替えた映像のフレームが、TS で書き出したものと違う（%d / %d 行）", strings.Count(a, "\n")+1, strings.Count(b, "\n")+1)
	}
	if v := probeStreams(t, out, "v"); len(v) != 1 || v[0]["codec_name"] != "h264" {
		t.Errorf("映像 %+v", v)
	}
}

func TestConvert_Cancel(t *testing.T) {
	// 受入基準 19: 中止すると、出力も途中のファイルも残らない
	path := testts.SmartFixture(t)
	info, _ := core.Scan(path, nil, nil)
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	started := false
	_, err := Convert(ctx, info, []core.TimeRange{{Start: 0, End: 7}}, filepath.Join(dir, "out.mp4"), ConvertOptions{FFmpeg: "ffmpeg", Codec: "av1", Quality: "high"}, func(p float64) {
		if p > 0 && !started {
			started = true
			cancel()
		}
	})
	if !errors.Is(err, core.ErrCancel) {
		t.Errorf("エラー %v、期待 ErrCancel", err)
	}
	if m, _ := filepath.Glob(filepath.Join(dir, "*")); len(m) != 0 {
		t.Errorf("ファイルが残った: %v", m)
	}
}

func TestConvert_Estimate(t *testing.T) {
	path := testts.SmartFixture(t)
	info, _ := core.Scan(path, nil, nil)
	est, err := EstimateConvert(context.Background(), info, []core.TimeRange{{Start: 0, End: 7}}, ConvertOptions{FFmpeg: "ffmpeg"})
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "out.mp4")
	if _, err := Convert(context.Background(), info, []core.TimeRange{{Start: 0, End: 7}}, out, ConvertOptions{FFmpeg: "ffmpeg"}, nil); err != nil {
		t.Fatal(err)
	}
	fi, _ := os.Stat(out)
	if ratio := float64(est.Bytes) / float64(fi.Size()); ratio < 0.5 || ratio > 2 {
		t.Errorf("目安 %d バイト、実際 %d バイト", est.Bytes, fi.Size())
	}
	if est.Elapsed <= 0 {
		t.Error("処理時間の目安が 0")
	}
}
