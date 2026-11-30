package smartcut

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/yuki-untitled/kittoku/core"
	"github.com/yuki-untitled/kittoku/internal/testts"
)

// H.264（AVCHD 風に合成した TS）のスマートカット。受入基準 11（AVCHD でも受入基準 1〜4 を満たす）と 5・7 を確かめる。
// 仕様: docs/spec/smart-cut.md#受入基準

// frameMD5s は、映像を [from, from+n) フレームだけデコードした、各フレームの画像のハッシュ。
func frameMD5s(t *testing.T, path string, from, n int) []string {
	t.Helper()
	vf := fmt.Sprintf("select='between(n\\,%d\\,%d)'", from, from+n-1)
	out, err := exec.Command("ffmpeg", "-v", "error", "-i", path, "-map", "0:v:0", "-vf", vf, "-fps_mode", "passthrough",
		"-f", "framemd5", "-").Output()
	if err != nil {
		t.Fatalf("framemd5: %v", err)
	}
	var sums []string
	for _, l := range strings.Split(string(out), "\n") {
		if l == "" || l[0] == '#' {
			continue
		}
		f := strings.Split(l, ",")
		sums = append(sums, strings.TrimSpace(f[len(f)-1]))
	}
	return sums
}

func TestSmartCut_H264(t *testing.T) {
	path := testts.AVCHDFixture(t)
	info, err := core.Scan(path, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := SmartSupported(info); err != nil {
		t.Fatalf("H.264 なのに使えない: %v", err)
	}
	fr, err := LoadFrames(info)
	if err != nil {
		t.Fatal(err)
	}
	if !fr.IsKey(0) || !fr.IsKey(15) || fr.IsKey(20) {
		t.Fatalf("IDR が 0.5 秒（15 フレーム）ごとのキーフレームになっていない")
	}
	dir := t.TempDir()
	cases := []struct {
		name       string
		start, end int
	}{
		{"両端がキーフレームでない", 20, 130}, // 受入基準 1 と同じ形（キーフレームでない位置から、キーフレームでない位置の直前まで）
		{"短い区間（キーフレームをまたがない）", 32, 40},
		{"末尾まで", 100, fr.Len()},
		{"先頭がキーフレーム", 30, 97},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			out := filepath.Join(dir, strconv.Itoa(c.start)+".mts")
			res, err := SmartExport(context.Background(), info, fr, [][2]int{{c.start, c.end}}, out, 0, SmartOptions{FFmpeg: "ffmpeg"}, nil)
			if err != nil {
				t.Fatal(err)
			}
			// 受入基準 1: フレーム数が一致
			if n := countFrames(t, out); n != c.end-c.start {
				t.Errorf("フレーム数 %d、期待 %d", n, c.end-c.start)
			}
			// 受入基準 3: エラー時に止める設定でデコードして、エラーも警告も出ない
			// （読み込みの「ファイルの末尾に音声の時刻が無く長さを決められない」という知らせは、デコードの警告ではないので除く。
			// 作り直した部分を、各絵のデコードの時刻に間に合う一番遅い位置へ送るため、末尾は映像だけになることがある）
			e, _ := exec.Command("ffmpeg", "-v", "warning", "-xerror", "-i", out, "-map", "0:v", "-f", "null", "-").CombinedOutput()
			for _, l := range strings.Split(strings.TrimSpace(string(e)), "\n") {
				if l != "" && !strings.Contains(l, "no PTS found at end of file") {
					t.Errorf("デコードでエラー・警告: %s", l)
				}
			}
			// 受入基準 5: フィールドの順（トップファースト）を保つ
			if f := ffprobeFields(t, out, "v:0", "field_order"); f["field_order"] != "tt" {
				t.Errorf("フィールドの順 %q", f["field_order"])
			}
			// 受入基準 2: 作り直していないフレームは、元とまったく同じ画像になる（元のデータをそのまま写しているため）
			src := frameMD5s(t, path, c.start, c.end-c.start)
			got := frameMD5s(t, out, 0, c.end-c.start)
			diff := 0
			for i := range min(len(src), len(got)) {
				if src[i] != got[i] {
					diff++
				}
			}
			if diff > res.Rebuilt {
				t.Errorf("元と違うフレームが %d 枚（作り直したのは %d 枚）", diff, res.Rebuilt)
			}
			// 受入基準 4: 作り直した部分も、見た目で区別できない（PSNR 35dB 以上）
			for i, p := range psnrFrames(t, &smartSrc{info: info, disp: fr.Disp}, out, c.start, c.end) {
				if p < 35 {
					t.Errorf("フレーム %d の PSNR %.1f dB", c.start+i, p)
					break
				}
			}
			// 書き出し前の表示（作り直す量の見積もり）が、実際に作り直した枚数と合う
			if est := fr.RebuildEstimate(c.start, c.end); est != res.Rebuilt {
				t.Errorf("見積もり %d 枚、実際 %d 枚", est, res.Rebuilt)
			}
			t.Logf("作り直し %d 枚・元と違う画像 %d 枚", res.Rebuilt, diff)
		})
	}
	// 2 区間をつなげても、つなぎ目で壊れない（連続性カウンタが途切れない）
	join := filepath.Join(dir, "join.mts")
	if _, err := SmartExport(context.Background(), info, fr, [][2]int{{20, 70}, {100, 160}}, join, 0, SmartOptions{FFmpeg: "ffmpeg"}, nil); err != nil {
		t.Fatal(err)
	}
	if n := countFrames(t, join); n != 110 {
		t.Errorf("つなげたフレーム数 %d、期待 110", n)
	}
	if e, _ := exec.Command("ffmpeg", "-v", "error", "-xerror", "-i", join, "-map", "0:v", "-f", "null", "-").CombinedOutput(); len(strings.TrimSpace(string(e))) > 0 {
		t.Errorf("つなぎ目でエラー: %s", e)
	}
	// 受入基準 7: 両端がキーフレームなら、作り直さない
	out := filepath.Join(dir, "keys.mts")
	res, err := SmartExport(context.Background(), info, fr, [][2]int{{15, 90}}, out, 0, SmartOptions{FFmpeg: "ffmpeg"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Lossless || res.Rebuilt != 0 {
		t.Errorf("両端がキーフレームなのに作り直した（%d 枚）", res.Rebuilt)
	}
}
