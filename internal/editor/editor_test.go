package editor

import (
	"errors"
	"github.com/yuki-untitled/kittoku/core/captions"
	"github.com/yuki-untitled/kittoku/core/smartcut"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	"github.com/yuki-untitled/kittoku/core"
)

// 仕様: docs/spec/gui.md#受入基準

// session は、0.5 秒ごとにキーフレームがある 8 秒の MPEG-2 の録画を開いた状態を作る。
func session(t *testing.T) *Session {
	t.Helper()
	ff := needFFmpeg(t)
	p := filepath.Join(t.TempDir(), "m2v.ts")
	if out, err := exec.Command(ff, "-v", "error", "-f", "lavfi", "-i", "testsrc2=size=320x240:rate=30000/1001",
		"-t", "8", "-c:v", "mpeg2video", "-g", "15", "-bf", "2", "-f", "mpegts", p).CombinedOutput(); err != nil {
		t.Skipf("合成映像を作れない: %v %s", err, out)
	}
	info, err := core.Scan(p, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	return New(info)
}

func TestSessionMove(t *testing.T) {
	s := session(t)
	// 受入基準 2・3: 1 つずつ動き、端で止まる
	for range 3 {
		s.GoTo(s.Cur + 1)
	}
	if s.Cur != 3 {
		t.Errorf("→ 3 回で %d", s.Cur)
	}
	s.GoTo(-5)
	if s.Cur != 0 {
		t.Errorf("先頭より前で %d", s.Cur)
	}
	s.GoTo(s.End() + 3)
	if s.Cur != s.End() {
		t.Errorf("末尾より後で %d", s.Cur)
	}
	if got := s.NearestPos(s.PosT(4) + 0.1); got != 4 {
		t.Errorf("時刻から位置 %d、期待 4", got)
	}
}

func TestSessionRange(t *testing.T) {
	s := session(t)
	// 受入基準 4: 終了を 5 番目にしたあと 10 番目で開始にすると、終了は末尾に戻る
	s.GoTo(4)
	s.SetOut()
	s.GoTo(9)
	s.SetIn()
	if s.In != 9 || s.Out != s.End() {
		t.Errorf("開始 %d・終了 %d", s.In, s.Out)
	}
	// 終了を開始より前にすると、開始は先頭に戻る
	s.GoTo(3)
	s.SetOut()
	if s.In != 0 || s.Out != 3 {
		t.Errorf("開始 %d・終了 %d", s.In, s.Out)
	}
	// 受入基準 5: 開始と終了が同じなら、区間を足さない
	s.GoTo(0)
	s.SetOut()
	if err := s.AddSeg(); !errors.Is(err, ErrEndBeforeStart) || len(s.Segs) != 0 {
		t.Errorf("同じ位置で区間を足せた: %v %v", err, s.Segs)
	}
	// 受入基準 6: 区間があれば、選択範囲ではなく区間を書き出す
	s.In, s.Out = 2, 5
	s.AddSeg()
	s.In, s.Out = 1, 9
	if r := s.ExportRanges(); !slices.Equal(r, [][2]int{{2, 5}}) {
		t.Errorf("書き出す範囲 %v", r)
	}
	s.DelSeg(0)
	if r := s.ExportRanges(); !slices.Equal(r, [][2]int{{1, 9}}) {
		t.Errorf("区間が無いときの範囲 %v", r)
	}
}

func TestSessionRemoveMode(t *testing.T) {
	// 仕様: docs/spec/remove-mode.md#受入基準
	s := session(t)
	s.In, s.Out = 2, 5
	s.AddSeg()
	s.SetMode(true, ModeInvert)
	if want := [][2]int{{0, 2}, {5, s.End()}}; !slices.Equal(s.Segs, want) {
		t.Errorf("反転した区間 %v、期待 %v", s.Segs, want)
	}
	if want := [][2]int{{2, 5}}; !slices.Equal(s.ExportRanges(), want) {
		t.Errorf("消す区間を除いた残り %v、期待 %v", s.ExportRanges(), want)
	}
	s.SetMode(false, ModeClear)
	if s.Remove || len(s.Segs) != 0 {
		t.Errorf("モード %v・区間 %v", s.Remove, s.Segs)
	}
}

func TestSessionSmartRoundTrip(t *testing.T) {
	// 仕様: docs/spec/smart-cut.md#有効化と位置の指定
	s := session(t)
	fr, err := smartcut.LoadFrames(s.Info)
	if err != nil {
		t.Fatal(err)
	}
	s.Frames = fr
	s.In, s.Out = 2, 5
	s.AddSeg()
	s.SetSmart(true)
	if s.PosCount() != fr.Len()+1 || !fr.IsKey(s.Segs[0][0]) {
		t.Fatalf("フレームの位置に直っていない: %v", s.Segs)
	}
	// フレーム単位で内側に縮めてからオフにすると、残す区間は外側のキーフレームへ広がる
	s.Segs[0] = [2]int{s.Segs[0][0] + 3, s.Segs[0][1] - 3}
	s.SetSmart(false)
	if !slices.Equal(s.Segs, [][2]int{{2, 5}}) {
		t.Errorf("オフにしたあとの区間 %v、期待 [[2 5]]", s.Segs)
	}
}

func TestSessionProject(t *testing.T) {
	s := session(t)
	s.In, s.Out = 1, 4
	s.AddSeg()
	s.In, s.Out = 6, 9
	s.AddSeg()
	s.Remove = true
	p := s.Project()
	s2 := New(s.Info)
	s2.ApplyProject(p)
	if !s2.Remove || !slices.Equal(s2.Segs, s.Segs) {
		t.Errorf("戻した区間 %v（モード %v）、期待 %v", s2.Segs, s2.Remove, s.Segs)
	}
}

func TestPlanJobs(t *testing.T) {
	r := [][2]int{{0, 2}, {4, 6}}
	if j := PlanJobs("/a/b_cut.ts", r, false); len(j) != 2 || j[0].Out != "/a/b_cut_001.ts" || j[1].Out != "/a/b_cut_002.ts" {
		t.Errorf("別ファイル %+v", j)
	}
	if j := PlanJobs("/a/b_cut.ts", r, true); len(j) != 1 || j[0].Out != "/a/b_cut.ts" || len(j[0].Segs) != 2 {
		t.Errorf("結合 %+v", j)
	}
	if j := PlanJobs("/a/b_cut.ts", r[:1], false); len(j) != 1 || j[0].Out != "/a/b_cut.ts" {
		t.Errorf("1 区間 %+v", j)
	}
}

func TestSessionCaptions(t *testing.T) {
	// 仕様: docs/spec/captions.md#受入基準（4・5）
	s := session(t)
	s.Captions = []captions.Caption{{Start: 1.0, End: 2.4, Text: "ケンティー!?"}, {Start: 3.1, End: 4.0, Text: "いつでも\nベスト"}}
	if got := s.FilterCaptions("けんてぃー！？"); !slices.Equal(got, []int{0}) {
		t.Errorf("検索 %v", got)
	}
	if got := s.FilterCaptions(""); len(got) != 2 {
		t.Errorf("空の検索 %v", got)
	}
	s.GoToCaption(1)
	if d := s.PosT(s.Cur) - 3.1; d > 0.51 || d < 0 {
		t.Errorf("字幕 2 へ移った位置 %.3f 秒", s.PosT(s.Cur))
	}
	if s.CaptionIndex() != 1 { // 選んだ字幕と、強調する字幕が一致する
		t.Errorf("字幕 2 を選んだあとの強調 %d", s.CaptionIndex())
	}
	s.GoTo(s.NearestPos(1.5))
	if s.CaptionIndex() != 0 {
		t.Errorf("1.5 秒の字幕 %d", s.CaptionIndex())
	}
	s.GoTo(s.NearestPos(2.8))
	if s.CaptionIndex() != -1 {
		t.Errorf("字幕の無い時刻で %d", s.CaptionIndex())
	}
	if l := s.CaptionLine(1); l != "0:00:03.100  いつでも ベスト" {
		t.Errorf("一覧の行 %q", l)
	}
}

func TestCaptionPos(t *testing.T) {
	// 仕様: docs/spec/captions.md#字幕の一覧から移動
	ts := []float64{0, 0.5, 1.0, 1.5, 2.0}
	posT := func(i int) float64 { return ts[i] }
	nearest := func(x float64) int { return int(x/0.5 + 0.5) }
	for _, c := range []struct {
		start, end float64
		want       int
	}{
		{0.6, 2.0, 2}, // 最も近いのは 0.5 秒（開始の前）だが、開始以降の 1.0 秒へ
		{1.0, 1.2, 2}, // ちょうど開始の位置
		{1.1, 1.3, 2}, // 開始以降の位置（1.5 秒）は表示が終わったあと → 最も近い位置
		{2.5, 3.0, 4}, // 開始以降に位置が無い → 最も近い位置（端）
	} {
		if got := CaptionPos(captions.Caption{Start: c.start, End: c.end}, len(ts), posT, func(x float64) int { return min(nearest(x), len(ts)-1) }); got != c.want {
			t.Errorf("%.1f〜%.1f 秒の字幕で位置 %d、期待 %d", c.start, c.end, got, c.want)
		}
	}
	if got := PosAtOrBefore(len(ts), posT, 1.4); got != 2 {
		t.Errorf("1.4 秒以前の位置 %d", got)
	}
	if got := PosAtOrBefore(len(ts), posT, -1); got != 0 {
		t.Errorf("先頭より前 %d", got)
	}
}

func TestSessionPlayStrip(t *testing.T) {
	// 仕様: docs/spec/playback.md#再生と停止（再生中のサムネイル一覧）
	s := session(t)
	s.Side = 2
	sl := s.PlayStrip(s.PosT(5) + 0.2)
	if !slices.Equal(sl.Pos, []int{3, 4, 5, 6, 7}) || sl.After != 8 {
		t.Errorf("位置 5 の少しあとの一覧 %v・右から入る %d", sl.Pos, sl.After)
	}
	if sl.T0 != s.PosT(5) || sl.T1 != s.PosT(6) {
		t.Errorf("中央の時刻 %.3f〜%.3f", sl.T0, sl.T1)
	}
	// 中央のキーフレームと次のキーフレームの中ほどでは、枠の半分だけずらす
	if f := sl.Frac((s.PosT(5) + s.PosT(6)) / 2); f < 0.49 || f > 0.51 {
		t.Errorf("中ほどのずらす量 %.3f", f)
	}
	if f := sl.Frac(s.PosT(6) + 1); f != 1 {
		t.Errorf("次のキーフレームを過ぎたずらす量 %.3f", f)
	}
	if s.Cur != 0 {
		t.Errorf("一覧を求めただけで現在位置が %d に動いた", s.Cur)
	}
}

func TestStepCaption(t *testing.T) {
	// 仕様: docs/spec/captions.md#字幕の一覧から移動（↑ / ↓ で前後の字幕へ）
	s := session(t)
	s.Captions = []captions.Caption{{Start: 1.0, End: 2.0}, {Start: 3.0, End: 4.0}, {Start: 5.0, End: 6.0}}
	at := func() int { return s.CaptionIndex() }
	if !s.StepCaption(1) || at() != 0 {
		t.Fatalf("先頭から ↓ で字幕 %d", at())
	}
	if !s.StepCaption(1) || at() != 1 {
		t.Fatalf("↓ で字幕 %d", at())
	}
	if !s.StepCaption(-1) || at() != 0 { // 字幕 2 の始まりにいるので、1 つ前へ
		t.Fatalf("↑ で字幕 %d", at())
	}
	s.GoTo(s.NearestPos(3.6))            // 字幕 2 の途中
	if !s.StepCaption(-1) || at() != 1 { // 途中にいるので、いまの字幕の始まりへ
		t.Fatalf("途中から ↑ で字幕 %d", at())
	}
	s.GoTo(s.NearestPos(5.5))
	if s.StepCaption(1) { // 最後の字幕より後には無い
		t.Fatal("最後の字幕の後で ↓ が動いた")
	}
}
