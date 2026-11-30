package project

import (
	"errors"
	"github.com/yuki-untitled/kittoku/core"
	"github.com/yuki-untitled/kittoku/core/smartcut"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// 仕様: docs/spec/project-file.md#受入基準

// 0.5 秒ごとのキーフレームと末尾（10 秒）を持つ境界
func testBounds() []core.KF {
	var b []core.KF
	for i := 0; i <= 20; i++ {
		b = append(b, core.KF{Pkt: int64(i) * 1000, T: float64(i) * 0.5})
	}
	return b
}

func writeFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

// 3 区間・消す区間モード・結合・m2ts のプロジェクトを、dir/rec.ts と dir/rec.ktk として保存する
func saveSample(t *testing.T, dir string) (src, proj string, b []core.KF, ranges [][2]int) {
	t.Helper()
	src = filepath.Join(dir, "rec.ts")
	writeFile(t, src, []byte(strings.Repeat("録画のかわり", 300000))) // 先頭・末尾の 1MiB を超える大きさ
	b = testBounds()
	ranges = [][2]int{{2, 4}, {6, 10}, {14, 20}}
	p := &Project{Mode: ModeRemove, Output: ProjectOutput{Format: "m2ts", Join: true}}
	for _, r := range ranges {
		p.Segments = append(p.Segments, NewSegment(b, r[0], r[1]))
	}
	proj = filepath.Join(dir, "rec"+ProjectExt)
	if err := SaveProject(proj, src, p); err != nil {
		t.Fatal(err)
	}
	return
}

func TestProjectSaveLoad(t *testing.T) {
	// 受入基準 1: 保存して開き直すと、同じ元ファイル・同じ区間・同じ出力設定に戻る
	dir := t.TempDir()
	src, proj, b, ranges := saveSample(t, dir)
	p, err := LoadProject(proj)
	if err != nil {
		t.Fatal(err)
	}
	if got := p.FindSource(proj); got != src {
		t.Errorf("元ファイル %q、期待 %q", got, src)
	}
	if ok, err := p.SourceMatches(src); err != nil || !ok {
		t.Errorf("同じ元ファイルなのに一致しない: %v %v", ok, err)
	}
	if got := p.BoundaryRanges(b); !reflect.DeepEqual(got, ranges) {
		t.Errorf("区間 %v、期待 %v", got, ranges)
	}
	if p.Mode != ModeRemove || p.Output != (ProjectOutput{Format: "m2ts", Join: true}) {
		t.Errorf("設定が戻らない: mode=%q output=%+v", p.Mode, p.Output)
	}
	if !strings.HasPrefix(p.App, "kittoku ") || p.Format != 1 { // スマートカットを使わなければ版 1
		t.Errorf("バージョンが記録されていない: app=%q format=%d", p.App, p.Format)
	}
	if _, err := os.Stat(proj + ".part"); !os.IsNotExist(err) {
		t.Errorf("一時ファイルが残っている")
	}
}

func TestProjectMoveFolder(t *testing.T) {
	// 受入基準 2: フォルダごと移動しても、相対パスで元ファイルが見つかる
	root := t.TempDir()
	dir := filepath.Join(root, "before")
	saveSample(t, dir)
	moved := filepath.Join(root, "after")
	if err := os.Rename(dir, moved); err != nil {
		t.Fatal(err)
	}
	proj := filepath.Join(moved, "rec"+ProjectExt)
	p, err := LoadProject(proj)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := p.FindSource(proj), filepath.Join(moved, "rec.ts"); got != want {
		t.Errorf("元ファイル %q、期待 %q", got, want)
	}
}

func TestProjectMissingSource(t *testing.T) {
	// 受入基準 3: 元ファイルが無ければ見つからない（GUI は場所を選ぶダイアログを出す）
	dir := t.TempDir()
	src, proj, _, _ := saveSample(t, dir)
	os.Remove(src)
	p, err := LoadProject(proj)
	if err != nil {
		t.Fatal(err)
	}
	if got := p.FindSource(proj); got != "" {
		t.Errorf("消した元ファイルが見つかった: %q", got)
	}
}

func TestProjectDifferentSource(t *testing.T) {
	// 受入基準 4: 別の録画は照合で一致しない（同じ大きさで末尾だけ違う場合も）
	dir := t.TempDir()
	src, proj, _, _ := saveSample(t, dir)
	p, err := LoadProject(proj)
	if err != nil {
		t.Fatal(err)
	}
	d, _ := os.ReadFile(src)
	d[len(d)-1] ^= 0xFF
	other := filepath.Join(dir, "other.ts")
	writeFile(t, other, d)
	if ok, err := p.SourceMatches(other); err != nil || ok {
		t.Errorf("別のファイルなのに一致した: %v %v", ok, err)
	}
}

func TestProjectReadableTimes(t *testing.T) {
	// 受入基準 6: テキストエディタで区間の時刻が読める
	dir := t.TempDir()
	_, proj, _, _ := saveSample(t, dir)
	d, _ := os.ReadFile(proj)
	for _, want := range []string{`"start": "0:00:01.000"`, `"end": "0:00:02.000"`, `"mode": "remove"`} {
		if !strings.Contains(string(d), want) {
			t.Errorf("%s が書かれていない:\n%s", want, d)
		}
	}
}

func TestProjectTooNew(t *testing.T) {
	// 新しい形式は読まずに、更新を促す
	proj := filepath.Join(t.TempDir(), "new"+ProjectExt)
	writeFile(t, proj, []byte(`{"format": 999, "segments": []}`))
	if _, err := LoadProject(proj); !errors.Is(err, ErrProjectTooNew) {
		t.Errorf("エラー %v、期待 ErrProjectTooNew", err)
	}
	notProj := filepath.Join(t.TempDir(), "x"+ProjectExt)
	writeFile(t, notProj, []byte(`{}`))
	if _, err := LoadProject(notProj); err == nil {
		t.Errorf("形式の版が無いファイルを読めてしまった")
	}
}

func TestProjectEditedTimes(t *testing.T) {
	// パケット位置が合わないとき（手で時刻を書き換えたときなど）は、時刻に最も近い境界を使う
	b := testBounds()
	p := &Project{Segments: []ProjectSegment{{Start: "0:00:03.1", End: "7.4", StartPkt: -1, EndPkt: -1}}}
	if got, want := p.BoundaryRanges(b), [][2]int{{6, 15}}; !reflect.DeepEqual(got, want) {
		t.Errorf("区間 %v、期待 %v", got, want)
	}
}

func TestParseTime(t *testing.T) {
	ok := map[string]float64{"125.5": 125.5, "0:02:05.500": 125.5, "2:05.5": 125.5, "1:00:00": 3600, "0": 0}
	for s, want := range ok {
		if got, err := ParseTime(s); err != nil || got != want {
			t.Errorf("ParseTime(%q) = %v, %v、期待 %v", s, got, err, want)
		}
	}
	for _, s := range []string{"", "abc", "1:60", "1.5:00", "-3", "1:2:3:4"} {
		if _, err := ParseTime(s); err == nil {
			t.Errorf("ParseTime(%q) が誤りにならない", s)
		}
	}
}

func TestProjectSmartFrames(t *testing.T) {
	// スマートカットのプロジェクトは版 2 で保存し、フレーム単位の位置が戻る
	dir := t.TempDir()
	src := filepath.Join(dir, "rec.ts")
	writeFile(t, src, []byte("x"))
	var pics []smartcut.Picture
	for i := 0; i < 30; i++ {
		typ := byte('B')
		if i%15 == 0 {
			typ = 'I'
		}
		pics = append(pics, smartcut.Picture{Coded: i, Pkt: int64(i * 10), PTS: int64(i) * 3003, DTS: int64(i) * 3003, Type: typ})
	}
	fr, err := smartcut.NewFrames(pics)
	if err != nil {
		t.Fatal(err)
	}
	p := &Project{Smart: true, Segments: []ProjectSegment{NewFrameSegment(fr, 4, 22)}}
	proj := filepath.Join(dir, "p"+ProjectExt)
	if err := SaveProject(proj, src, p); err != nil {
		t.Fatal(err)
	}
	got, err := LoadProject(proj)
	if err != nil {
		t.Fatal(err)
	}
	if got.Format != 2 || !got.Smart {
		t.Errorf("版 %d、smart %v", got.Format, got.Smart)
	}
	if r := got.FrameRanges(fr); !reflect.DeepEqual(r, [][2]int{{4, 22}}) {
		t.Errorf("区間 %v", r)
	}
	// フレームの番号が無ければ、時刻から戻す
	got.Segments[0].StartFrame, got.Segments[0].EndFrame = nil, nil
	if r := got.FrameRanges(fr); !reflect.DeepEqual(r, [][2]int{{4, 22}}) {
		t.Errorf("時刻から戻した区間 %v", r)
	}
}

func TestFramesRebuildEstimate(t *testing.T) {
	// I B B P B B …（15 枚ごとに I）。表示の順番で並べた一覧
	var pics []smartcut.Picture
	for i := 0; i < 60; i++ {
		typ := byte('B')
		switch {
		case i%15 == 0:
			typ = 'I'
		case i%3 == 0:
			typ = 'P'
		}
		pics = append(pics, smartcut.Picture{Coded: i, Pkt: int64(i), PTS: int64(i) * 3003, DTS: int64(i) * 3003, Type: typ})
	}
	fr, _ := smartcut.NewFrames(pics)
	cases := []struct{ s, e, want int }{
		{15, 45, 0},  // 両端がキーフレーム
		{20, 45, 10}, // 先頭: 20〜29（次の I は 30）
		{15, 41, 1},  // 末尾: 最後のアンカー 39 の後ろの 40 の 1 枚
		{20, 24, 4},  // 区間の中に I が無い
		{20, fr.Len(), 10},
	}
	for _, c := range cases {
		if got := fr.RebuildEstimate(c.s, c.e); got != c.want {
			t.Errorf("RebuildEstimate(%d, %d) = %d、期待 %d", c.s, c.e, got, c.want)
		}
	}
	if fr.KeyAtOrBefore(29) != 15 || fr.KeyAtOrAfter(16) != 30 || fr.KeyAtOrAfter(46) != fr.Len() {
		t.Error("前後のキーフレームが違う")
	}
}
