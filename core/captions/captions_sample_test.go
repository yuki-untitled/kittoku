package captions

import (
	"github.com/yuki-untitled/kittoku/core"
	"math"
	"strings"
	"testing"

	"github.com/yuki-untitled/kittoku/internal/sampletest"
)

// 受入基準 1: 実際の録画の字幕が、説明ファイルの「字幕の例」と同じ本文・開始時刻 0.1 秒以内で読める。
// 仕様: docs/spec/captions.md#受入基準
func TestReadCaptions_Samples(t *testing.T) {
	ss := sampletest.Filter(t, sampletest.List(t), "字幕の例あり", func(s sampletest.Sample) bool { return len(s.Desc.Captions) > 0 })
	for _, s := range ss {
		info, err := core.Scan(s.Path, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		cs, err := ReadCaptions(info, nil)
		if err != nil {
			t.Fatalf("%s: %v", s.Name, err)
		}
		for _, ex := range s.Desc.Captions {
			want := strings.ReplaceAll(ex.Text, "\\n", "\n")
			found := false
			for _, c := range cs {
				if math.Abs(c.Start-ex.Sec) <= 0.1 && c.Text == want {
					found = true
					break
				}
			}
			if !found {
				near := ""
				if i := CaptionAt(cs, ex.Sec); i >= 0 {
					near = cs[i].Text
				}
				t.Errorf("%s: %.1f 秒の「%s」が読めない（その時刻の字幕: %q）", s.Name, ex.Sec, want, near)
			}
		}
	}
}
