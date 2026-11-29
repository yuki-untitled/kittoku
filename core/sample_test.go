package core

import (
	"math"
	"path/filepath"
	"testing"

	"github.com/yuki-untitled/kittoku/internal/sampletest"
)

// 実際の録画（samples/ か KITTOKU_SAMPLES）を使うテスト。サンプルが無ければ skip する。
// 失敗のメッセージには、サンプルの名前・時刻・数値だけを出し、映像や音声のデータは出さない。
// 仕様: docs/spec/sample-tests.md
// 仕様: docs/spec/ts-input.md#受入基準
// 仕様: docs/spec/cut-export.md#受入基準

func TestSamples_Scan(t *testing.T) {
	for _, s := range sampletest.List(t) {
		t.Run(s.Name, func(t *testing.T) {
			info, err := Scan(s.Path, nil, nil)
			if err != nil {
				t.Fatalf("読み込めない: %v", err)
			}
			if c := s.Codec(); c != "" && info.CodecName() != c {
				t.Errorf("コーデック %s、説明では %s", info.CodecName(), c)
			}
			if p := s.PacketSize(); p != 0 && info.PSize != p {
				t.Errorf("パケット %d バイト、説明では %d バイト", info.PSize, p)
			}
			if len(info.Keyframes) < 2 || info.Duration <= 0 {
				t.Fatalf("キーフレーム %d 個、長さ %.3f 秒", len(info.Keyframes), info.Duration)
			}
			// キーフレームは時刻順に並び、間隔が極端に空かない（地デジ・AVCHD は 0.5〜1 秒ごと）
			for i := 1; i < len(info.Keyframes); i++ {
				d := info.Keyframes[i].T - info.Keyframes[i-1].T
				if d <= 0 || d > 5 {
					t.Errorf("キーフレーム %d → %d の間隔が %.3f 秒（%.3f 秒付近）", i-1, i, d, info.Keyframes[i].T)
					break
				}
			}
		})
	}
}

// 真ん中あたりの約 10 秒を切り出し、切り出したファイルを読み直して、キーフレームの数と長さが合うことを確かめる。
// 188 → 192 バイトへの形式の変換もあわせて確かめる。
func TestSamples_ExportRoundTrip(t *testing.T) {
	for _, s := range sampletest.List(t) {
		t.Run(s.Name, func(t *testing.T) {
			info, err := Scan(s.Path, nil, nil)
			if err != nil {
				t.Fatalf("読み込めない: %v", err)
			}
			b := info.Boundaries()
			i := len(b) / 3
			j := i + 1
			for j < len(b)-1 && b[j].T-b[i].T < 10 {
				j++
			}
			if j <= i {
				t.Skip("短すぎる")
			}
			want := b[j].T - b[i].T
			for _, psize := range []int{0, 192, 188} {
				out := filepath.Join(t.TempDir(), "out.ts")
				if _, err := Export(info, [][2]int64{{b[i].Pkt, b[j].Pkt}}, out, psize, nil, nil); err != nil {
					t.Fatalf("書き出せない（%d バイト）: %v", psize, err)
				}
				got, err := Scan(out, nil, nil)
				if err != nil {
					t.Fatalf("書き出したファイルを読めない（%d バイト）: %v", psize, err)
				}
				if psize != 0 && got.PSize != psize {
					t.Errorf("パケット %d バイト、期待 %d", got.PSize, psize)
				}
				if len(got.Keyframes) != j-i {
					t.Errorf("%s〜%s を切り出すと、キーフレーム %d 個、期待 %d 個（%d バイト）",
						FmtTime(b[i].T), FmtTime(b[j].T), len(got.Keyframes), j-i, psize)
				}
				// 長さは、最後の GOP の分だけ短く見えることがあるので 1 GOP（最大 1 秒）まで許す
				if math.Abs(got.Duration-want) > 1.0 {
					t.Errorf("長さ %.3f 秒、期待 %.3f 秒（%d バイト）", got.Duration, want, psize)
				}
			}
		})
	}
}
