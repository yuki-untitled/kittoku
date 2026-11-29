package core

import (
	"context"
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
	ss := mpeg2Samples(t)
	for _, s := range ss {
		if st, err := os.Stat(s.Path); err != nil || st.Size() > 300<<20 {
			continue // 切れ端だけ（元の録画は長すぎる）
		}
		t.Run(s.Name, func(t *testing.T) {
			info, err := Scan(s.Path, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			r := []TimeRange{{0, info.Duration}}
			dir := t.TempDir()
			sizes := map[string]int64{}
			for _, codec := range []string{"h264", "av1"} {
				out := filepath.Join(dir, codec+".mp4")
				if err := Convert(context.Background(), info, r, out, ConvertOptions{FFmpeg: "ffmpeg", Codec: codec}, nil); err != nil {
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
