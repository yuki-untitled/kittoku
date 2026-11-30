// Package testts は、テスト用の TS を ffmpeg で合成する（core と、その下の package のテストで共通に使う）。
// 録画ファイルは著作権の都合でリポジトリに入れないため、テストのたびに作る。
// core を使うと、core のテストから import できなくなる（循環）ため、ここでは core を使わない。
// 仕様: docs/spec/sample-tests.md
package testts

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/yuki-untitled/kittoku/internal/sampletest"
)

// FixtureSet は、ffmpeg で合成したテスト用の TS（実行のたびに作り、テストの最後に Cleanup で消す）。
type FixtureSet struct {
	Dir       string
	MPEG2     string // 188byte, MPEG-2 + 音声2本（副音声相当）, 約6秒, GOP 15
	H264M2TS  string // 192byte, H.264 + AAC（AVCHD 相当）
	HEVC      string // 188byte, HEVC
	AudioOnly string // 映像なし
	MP4       string // TS ではない
	Wrap      string // PTS/PCR が途中で一周する
	PMTSwitch string // 前半は音声1本、後半は音声2本（途中で PMT が変わる）
	PMTSplit  int64  // pmtSwitch の後半が始まるバイト位置
}

var (
	fxOnce sync.Once
	fx     *FixtureSet
	fxErr  string
)

// FFmpegAvailable は、ffmpeg と ffprobe が使えるか。
func FFmpegAvailable() bool {
	_, e1 := exec.LookPath("ffmpeg")
	_, e2 := exec.LookPath("ffprobe")
	return e1 == nil && e2 == nil
}

// Fixtures は、合成したテスト用の TS を返す（初めて呼んだときに作る）。ffmpeg が無ければ skip する
// （CI では KITTOKU_REQUIRE_FFMPEG=1 で失敗にする）。
func Fixtures(t *testing.T) *FixtureSet {
	t.Helper()
	if !FFmpegAvailable() {
		if os.Getenv("KITTOKU_REQUIRE_FFMPEG") == "1" {
			t.Fatal("ffmpeg / ffprobe が見つかりません（KITTOKU_REQUIRE_FFMPEG=1）")
		}
		t.Skip("ffmpeg / ffprobe が無いため skip")
	}
	fxOnce.Do(func() {
		dir, err := os.MkdirTemp("", "kittoku-test-")
		if err != nil {
			fxErr = err.Error()
			return
		}
		f := &FixtureSet{Dir: dir}
		p := func(n string) string { return filepath.Join(dir, n) }
		video := []string{"-f", "lavfi", "-i", "testsrc2=size=320x240:rate=30000/1001"}
		tone := func(hz int) []string {
			return []string{"-f", "lavfi", "-i", "sine=f=" + strconv.Itoa(hz) + ":sample_rate=48000"}
		}
		gen := func(out string, args ...string) bool {
			a := append([]string{"-hide_banner", "-loglevel", "error", "-y"}, args...)
			a = append(a, out)
			if b, err := exec.Command("ffmpeg", a...).CombinedOutput(); err != nil {
				fxErr = "ffmpeg " + strings.Join(a, " ") + ": " + err.Error() + "\n" + string(b)
				return false
			}
			return true
		}
		cat := func(parts ...[]string) []string {
			var o []string
			for _, x := range parts {
				o = append(o, x...)
			}
			return o
		}
		mpeg2 := []string{"-c:v", "mpeg2video", "-g", "15", "-b:v", "1M", "-c:a", "mp2"}

		f.MPEG2 = p("mpeg2.ts")
		f.H264M2TS = p("h264.m2ts")
		f.HEVC = p("hevc.ts")
		f.AudioOnly = p("audio.ts")
		f.MP4 = p("sample.mp4")
		f.Wrap = p("wrap.ts")
		f.PMTSwitch = p("pmtswitch.ts")
		partA, partB := p("partA.ts"), p("partB.ts")

		ok := gen(f.MPEG2, cat(video, tone(440), tone(880), []string{"-t", "6", "-map", "0:v", "-map", "1:a", "-map", "2:a"}, mpeg2, []string{"-f", "mpegts"})...) &&
			gen(f.H264M2TS, cat(video, tone(440), []string{"-t", "6", "-c:v", "libx264", "-g", "30", "-c:a", "aac", "-mpegts_m2ts_mode", "1", "-f", "mpegts"})...) &&
			gen(f.HEVC, cat(video, []string{"-t", "6", "-c:v", "libx265", "-x265-params", "keyint=30:min-keyint=30:log-level=error", "-f", "mpegts"})...) &&
			gen(f.AudioOnly, cat(tone(440), []string{"-t", "2", "-c:a", "mp2", "-f", "mpegts"})...) &&
			gen(f.MP4, cat(video, []string{"-t", "2", "-c:v", "libx264", "-f", "mp4"})...) &&
			gen(f.Wrap, cat(video, tone(440), []string{"-t", "8"}, mpeg2, []string{"-output_ts_offset", "95438", "-f", "mpegts"})...) &&
			gen(partA, cat(video, tone(440), []string{"-t", "4", "-map", "0:v", "-map", "1:a"}, mpeg2, []string{"-f", "mpegts"})...) &&
			gen(partB, cat(video, tone(440), tone(880), []string{"-t", "4", "-map", "0:v", "-map", "1:a", "-map", "2:a"}, mpeg2, []string{"-output_ts_offset", "4", "-f", "mpegts"})...)
		if !ok {
			return
		}
		a, _ := os.ReadFile(partA)
		b, _ := os.ReadFile(partB)
		if err := os.WriteFile(f.PMTSwitch, append(append([]byte{}, a...), b...), 0o644); err != nil {
			fxErr = err.Error()
			return
		}
		f.PMTSplit = int64(len(a))
		fx = f
	})
	if fx == nil {
		t.Fatalf("テスト用 TS の生成に失敗: %s", fxErr)
	}
	return fx
}

var (
	smartFxOnce sync.Once
	smartFx     string
	smartFxErr  string
)

// SmartFixture は、MPEG-2・1080i 相当のインターレース（トップファースト）・open GOP（I B B P、15 枚）・16:9 の TS を作る。
func SmartFixture(t *testing.T) string {
	t.Helper()
	if !FFmpegAvailable() {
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

// MPEG2Samples は、実際の録画のうち地デジ MPEG-2 のもの（無ければ・-short なら skip）。
func MPEG2Samples(t *testing.T) []sampletest.Sample {
	t.Helper()
	if testing.Short() {
		t.Skip("時間がかかるため -short では skip")
	}
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg が無いため skip")
	}
	return sampletest.Filter(t, sampletest.List(t), "地デジ MPEG-2", func(s sampletest.Sample) bool {
		return s.Codec() == "MPEG-2"
	})
}

var (
	avchdOnce sync.Once
	avchdFx   string
	avchdErr  string
)

// AVCHDFixture は、AVCHD とほぼ同じ形式（H.264 High・1080i トップファースト・IDR は 0.5 秒ごと・B 2 枚・AC-3・
// 192 バイトのパケット・PID 0x1011 / 0x1100）の、6 秒の TS を作る（tools/mkavchd.sh と同じ作り方を小さくしたもの）。
// 仕様: docs/spec/smart-cut.md#受入基準（受入基準 11）
func AVCHDFixture(t *testing.T) string {
	t.Helper()
	if !FFmpegAvailable() {
		if os.Getenv("KITTOKU_REQUIRE_FFMPEG") == "1" {
			t.Fatal("ffmpeg / ffprobe が見つかりません（KITTOKU_REQUIRE_FFMPEG=1）")
		}
		t.Skip("ffmpeg / ffprobe が無いため skip")
	}
	avchdOnce.Do(func() {
		dir, err := os.MkdirTemp("", "kittoku-avchd-")
		if err != nil {
			avchdErr = err.Error()
			return
		}
		p := filepath.Join(dir, "avchd.mts")
		out, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "testsrc2=size=960x540:rate=60000/1001",
			"-f", "lavfi", "-i", "sine=f=440:sample_rate=48000", "-t", "6",
			"-filter_complex", "[0:v]tinterlace=mode=interleave_top,setfield=tff,setsar=1[v]", "-map", "[v]", "-map", "1:a",
			"-c:v", "libx264", "-preset", "faster", "-profile:v", "high", "-level", "4.0", "-pix_fmt", "yuv420p",
			"-flags", "+ilme+ildct", "-x264-params", "interlaced=1:tff=1:keyint=15:min-keyint=15:bframes=2:scenecut=0",
			"-b:v", "6M", "-maxrate", "12M", "-bufsize", "6M", "-c:a", "ac3", "-b:a", "192k",
			"-streamid", "0:0x1011", "-streamid", "1:0x1100", "-mpegts_m2ts_mode", "1", "-f", "mpegts", p).CombinedOutput()
		if err != nil {
			avchdErr = err.Error() + string(out)
			return
		}
		avchdFx = p
	})
	if avchdFx == "" {
		t.Fatalf("テスト用の AVCHD 風の TS を作れない: %s", avchdErr)
	}
	return avchdFx
}

// Cleanup は、合成した TS を消す（各 package の TestMain の最後に呼ぶ）。
func Cleanup() {
	if fx != nil {
		os.RemoveAll(fx.Dir)
	}
	if smartFx != "" {
		os.RemoveAll(filepath.Dir(smartFx))
	}
	if avchdFx != "" {
		os.RemoveAll(filepath.Dir(avchdFx))
	}
}
