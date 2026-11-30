package convert

import (
	"context"
	"github.com/yuki-untitled/kittoku/core"
	"github.com/yuki-untitled/kittoku/core/captions"
	"github.com/yuki-untitled/kittoku/internal/testts"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yuki-untitled/kittoku/internal/sampletest"
)

// MP4 への変換を、実際の地デジ録画（切れ端）で確かめる。時間がかかるので -short では skip。
// 仕様: docs/spec/convert.md#受入基準

func TestConvert_Samples(t *testing.T) {
	ss := testts.MPEG2Samples(t)
	for _, s := range ss {
		if st, err := os.Stat(s.Path); err != nil || st.Size() > 300<<20 {
			continue // 切れ端だけ（元の録画は長すぎる）
		}
		t.Run(s.Name, func(t *testing.T) {
			info, err := core.Scan(s.Path, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			r := []core.TimeRange{{Start: 0, End: info.Duration}}
			dir := t.TempDir()
			sizes := map[string]int64{}
			for _, codec := range []string{"h264", "av1"} {
				out := filepath.Join(dir, codec+".mp4")
				if _, err := Convert(context.Background(), info, r, out, ConvertOptions{FFmpeg: "ffmpeg", Codec: codec}, nil); err != nil {
					t.Fatalf("%s: %v", codec, err)
				}
				st, _ := os.Stat(out)
				sizes[codec] = st.Size()
				v := probeStreams(t, out, "v")
				// 受入基準 6・7
				if v[0]["field_order"] != "progressive" || v[0]["display_aspect_ratio"] != "16:9" && v[0]["sample_aspect_ratio"] != "1:1" {
					t.Errorf("%s: 映像 %+v", codec, v[0])
				}
				if w, h := v[0]["width"], v[0]["height"]; w != "1920" || h != "1080" {
					t.Errorf("%s: %sx%s（1920x1080 で 16:9 になるはず）", codec, w, h)
				}
				// 音声と映像を最後までデコードして、エラーが出ない
				e, _ := exec.Command("ffmpeg", "-v", "error", "-i", out, "-f", "null", "-").CombinedOutput()
				if n := strings.Count(strings.TrimSpace(string(e)), "\n"); len(strings.TrimSpace(string(e))) > 0 {
					t.Errorf("%s: デコードでエラーが %d 行: %s", codec, n+1, firstLine(string(e)))
				}
			}
			// 受入基準 5（一般的な番組で元の 40% 以下）は、番組の種類によるので記録だけする。受入基準 20: AV1 は H.264 より小さい
			st, _ := os.Stat(s.Path)
			if sizes["av1"] >= sizes["h264"] {
				t.Errorf("AV1（%d）が H.264（%d）より小さくない", sizes["av1"], sizes["h264"])
			}
			t.Logf("元 %d MB → H.264 %d MB（%.0f%%）・AV1 %d MB", st.Size()>>20, sizes["h264"]>>20,
				100*float64(sizes["h264"])/float64(st.Size()), sizes["av1"]>>20)
		})
	}
	_ = sampletest.EnvVar
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

// 受入基準 6（captions.md）: 字幕のある録画を区間で MP4 にすると、字幕トラックが 1 本入り、時刻が区間に合わせてずれる。
// 仕様: docs/spec/captions.md#受入基準
func TestConvert_CaptionsSample(t *testing.T) {
	ss := sampletest.Filter(t, testts.MPEG2Samples(t), "切れ端", func(s sampletest.Sample) bool {
		st, err := os.Stat(s.Path)
		return err == nil && st.Size() < 300<<20
	})
	for _, s := range ss {
		info, err := core.Scan(s.Path, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		cs, _ := captions.ReadCaptions(info, nil)
		var c *captions.Caption
		for i := range cs {
			if cs[i].Start > 5 && cs[i].End < info.Duration-5 {
				c = &cs[i]
				break
			}
		}
		if c == nil {
			continue // 字幕の無い切れ端
		}
		r := core.TimeRange{Start: c.Start - 3, End: c.End + 2}
		out := filepath.Join(t.TempDir(), "c.mp4")
		res, err := Convert(context.Background(), info, []core.TimeRange{r}, out, ConvertOptions{FFmpeg: "ffmpeg", Quality: "small"}, nil)
		if err != nil {
			t.Fatalf("%s: %v", s.Name, err)
		}
		if sub := probeStreams(t, out, "s"); len(sub) != 1 || sub[0]["codec_name"] != "mov_text" || res.Captions == 0 {
			t.Fatalf("%s: 字幕トラック %v（%d 件）", s.Name, sub, res.Captions)
		}
		o, err := exec.Command("ffmpeg", "-v", "error", "-i", out, "-map", "0:s:0", "-f", "srt", "-").Output()
		if err != nil {
			t.Fatal(err)
		}
		first := strings.SplitN(strings.TrimSpace(string(o)), "\n", 3)
		if len(first) < 3 || !strings.HasPrefix(first[1], "00:00:03,") && !strings.HasPrefix(first[1], "00:00:02,9") {
			t.Errorf("%s: 最初の字幕の時刻 %q、期待 3 秒前後（元 %.3f 秒の「%s」）", s.Name, first, c.Start, c.Text)
		}
		t.Logf("%s: %s", s.Name, strings.ReplaceAll(string(o[:min(len(o), 120)]), "\n", " / "))
		return
	}
	t.Skip("字幕のある切れ端が無い")
}
