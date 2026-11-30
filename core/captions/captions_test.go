package captions

import (
	"bytes"
	"github.com/yuki-untitled/kittoku/core"
	"github.com/yuki-untitled/kittoku/internal/testts"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// 仕様: docs/spec/captions.md#受入基準

// statementPES は、本文 body の字幕文（第 1 言語）を、字幕の PES のデータ部に包む。
func statementPES(body []byte) []byte {
	unit := append([]byte{0x1F, 0x20, byte(len(body) >> 16), byte(len(body) >> 8), byte(len(body))}, body...)
	sd := append([]byte{0x00, byte(len(unit) >> 16), byte(len(unit) >> 8), byte(len(unit))}, unit...)
	dg := append([]byte{0x01 << 2, 0, 0, byte(len(sd) >> 8), byte(len(sd))}, sd...)
	dg = append(dg, 0, 0) // CRC（読まない）
	return append([]byte{0x80, 0xFF, 0xF0}, dg...)
}

func decodeOne(t *testing.T, body ...byte) captionEvent {
	t.Helper()
	evs := newB24Decoder().decodePES(statementPES(body))
	if len(evs) != 1 {
		t.Fatalf("字幕文が %d 個", len(evs))
	}
	return evs[0]
}

func TestB24Text(t *testing.T) {
	// 漢字「字幕」（JIS 0x3B7A・0x4B6B）、ひらがな「です」（GR の G2）、改行、英数「OK」（LS1 で G1）
	ev := decodeOne(t, 0x0C, 0x3B, 0x7A, 0x4B, 0x6B, 0xC7, 0xB9, 0x0D, 0x0E, 0x4F, 0x4B)
	if !ev.clear || ev.text != "字幕です\nＯＫ" {
		t.Errorf("本文 %q（消す %v）", ev.text, ev.clear)
	}
	// 中型（MSZ）の英数は半角
	if ev := decodeOne(t, 0x89, 0x0E, 0x4F, 0x4B, 0x20, 0x31); ev.text != "OK 1" {
		t.Errorf("中型の英数 %q", ev.text)
	}
}

func TestB24SymbolsAndGaiji(t *testing.T) {
	// 受入基準 2: 追加記号 [字]（90 区 54 点）は Unicode の 🈑 に。1 バイトの外字（DRCS-1 を G0 に）は 〓 に
	ev := decodeOne(t, 0x7A, 0x56, 0x1B, 0x28, 0x20, 0x41, 0x21, 0x1B, 0x24, 0x42, 0x3B, 0x7A)
	if ev.text != "🈑〓字" || ev.gaiji != 1 {
		t.Errorf("本文 %q・外字 %d", ev.text, ev.gaiji)
	}
}

func TestB24RubyAndTime(t *testing.T) {
	// 小型（SSZ）の文字はルビとして除く。TIME で表示の長さ 3.5 秒
	ev := decodeOne(t, 0x88, 0xA4, 0xA2, 0x8A, 0x3B, 0x7A, 0x9D, 0x20, 0x40+35)
	if ev.text != "字" || ev.duration != 3.5 {
		t.Errorf("本文 %q・長さ %.1f", ev.text, ev.duration)
	}
}

func TestCaptionEnds(t *testing.T) {
	// 受入基準 3: 消す指示・表示の長さ・次の字幕の始まり、のうち早いほうで終わる
	var b captionBuilder
	b.add(1, captionEvent{text: "A"})
	b.add(3, captionEvent{clear: true})            // A は 3 秒で消える
	b.add(4, captionEvent{text: "B", duration: 2}) // B は 6 秒まで
	b.add(10, captionEvent{text: "C"})
	b.add(12, captionEvent{text: "D"}) // C は D の始まりで終わる
	cs := b.finish(20)                 // D は録画の終わりまで
	want := []Caption{{Start: 1, End: 3, Text: "A"}, {Start: 4, End: 6, Text: "B"}, {Start: 10, End: 12, Text: "C"}, {Start: 12, End: 20, Text: "D"}}
	if len(cs) != len(want) {
		t.Fatalf("字幕 %+v", cs)
	}
	for i := range want {
		if cs[i] != want[i] {
			t.Errorf("%d: %+v、期待 %+v", i, cs[i], want[i])
		}
	}
	if CaptionAt(cs, 2) != 0 || CaptionAt(cs, 3.5) != -1 || CaptionAt(cs, 12) != 3 {
		t.Error("時刻から字幕を引けない")
	}
}

func TestClipCaptions(t *testing.T) {
	// 受入基準 6 の土台: 区間に合わせてずらし、区間の外は除き、境をまたぐものは中だけにする
	cs := []Caption{{Start: 5, End: 8, Text: "a"}, {Start: 630, End: 633, Text: "b"}, {Start: 1198, End: 1203, Text: "c"}, {Start: 1500, End: 1502, Text: "d"}}
	got := ClipCaptions(cs, []core.TimeRange{{Start: 600, End: 1200}, {Start: 1400, End: 1600}})
	want := []Caption{{Start: 30, End: 33, Text: "b"}, {Start: 598, End: 600, Text: "c"}, {Start: 700, End: 702, Text: "d"}}
	if len(got) != len(want) {
		t.Fatalf("%+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("%d: %+v、期待 %+v", i, got[i], want[i])
		}
	}
}

func TestFoldForSearch(t *testing.T) {
	// 仕様: docs/spec/captions.md#字幕の一覧から移動
	if a, b := FoldForSearch("ケンティー!? ＡＢＣ"), FoldForSearch("けんてぃー！？　abc"); a != b {
		t.Errorf("%q と %q が一致しない", a, b)
	}
	if a, b := FoldForSearch("ｶﾞｯｺｳ ﾊﾟﾝ"), FoldForSearch("がっこう ぱん"); a != b {
		t.Errorf("%q と %q が一致しない", a, b)
	}
}

func TestWriteSRT(t *testing.T) {
	// 受入基準 9: ffmpeg で読める SRT
	var buf bytes.Buffer
	WriteSRT(&buf, []Caption{{Start: 1.5, End: 3, Text: "一行目\n二行目"}, {Start: 3661.25, End: 3662, Text: "B"}})
	want := "1\n00:00:01,500 --> 00:00:03,000\n一行目\n二行目\n\n2\n01:01:01,250 --> 01:01:02,000\nB\n\n"
	if buf.String() != want {
		t.Errorf("SRT:\n%s", buf.String())
	}
	if _, err := exec.LookPath("ffmpeg"); err == nil {
		p := filepath.Join(t.TempDir(), "a.srt")
		os.WriteFile(p, buf.Bytes(), 0o644)
		out, err := exec.Command("ffmpeg", "-v", "error", "-i", p, "-f", "srt", "-").Output()
		if err != nil || strings.Count(string(out), "-->") != 2 {
			t.Errorf("ffmpeg で読めない: %v %s", err, out)
		}
	}
}

func TestReadCaptionsNone(t *testing.T) {
	// 受入基準 7: 字幕の無い録画では、エラーにならず空
	info, _ := core.Scan(testts.SmartFixture(t), nil, nil)
	cs, err := ReadCaptions(info, nil)
	if err != nil || len(cs) != 0 {
		t.Errorf("字幕 %d 個、エラー %v", len(cs), err)
	}
}

// statementUnits は、データユニット（パラメータとデータの組）を並べた字幕文を、PES のデータ部に包む。
func statementUnits(units ...[]byte) []byte {
	var loop []byte
	for i := 0; i+1 < len(units); i += 2 {
		u := units[i+1]
		loop = append(loop, 0x1F, units[i][0], byte(len(u)>>16), byte(len(u)>>8), byte(len(u)))
		loop = append(loop, u...)
	}
	sd := append([]byte{0x00, byte(len(loop) >> 16), byte(len(loop) >> 8), byte(len(loop))}, loop...)
	dg := append([]byte{0x01 << 2, 0, 0, byte(len(sd) >> 8), byte(len(sd))}, sd...)
	return append([]byte{0x80, 0xFF, 0xF0}, append(dg, 0, 0)...)
}

func csiSeq(params string, final byte) []byte {
	return append(append([]byte{0x9B}, params...), 0x20, final)
}

func TestB24Layout(t *testing.T) {
	// 受入基準 4-3: 表示領域・文字の大きさ・間隔・位置から、文字の枠の位置が決まる
	var body []byte
	body = append(body, 0x0C)
	body = append(body, csiSeq("620;480", 0x56)...)                     // SDF
	body = append(body, csiSeq("170;30", 0x5F)...)                      // SDP
	body = append(body, csiSeq("36;36", 0x57)...)                       // SSM
	body = append(body, csiSeq("4", 0x58)...)                           // SHS
	body = append(body, csiSeq("24", 0x59)...)                          // SVS
	body = append(body, 0x1C, 0x41, 0x42)                               // APS: 1 行目・2 文字目（0 から）
	body = append(body, 0x81, 0x3B, 0x7A)                               // 赤で「字」
	body = append(body, 0x89, 0x0E, 0x41)                               // 中型で「A」
	body = append(body, 0x0F, 0x90, 0x20, 0x04, 0x90, 0x48, 0x3B, 0x7A) // LS0 で漢字に戻し、パレット 4 の 8 番の色で「字」
	evs := newB24Decoder().decodePES(statementPES(body))
	sc := evs[0].screen
	if sc == nil || sc.PlaneW != 960 || len(sc.Chars) != 3 {
		t.Fatalf("配置 %+v", sc)
	}
	c := sc.Chars[0]
	if c.X != 250 || c.Y != 90 || c.W != 40 || c.H != 60 || c.GX != 2 || c.GY != 12 || c.GW != 36 || c.FG != aribCLUT[0][1] {
		t.Errorf("1 文字目 %+v", c)
	}
	if c := sc.Chars[1]; c.X != 290 || c.W != 20 || c.GW != 18 || c.Text != "A" {
		t.Errorf("中型の文字 %+v", c)
	}
	if c := sc.Chars[2]; c.X != 310 || c.FG != aribCLUT[4][8] {
		t.Errorf("パレット 4 の色 %+v", c)
	}
}

func TestB24DRCS(t *testing.T) {
	// 受入基準 2: 外字の絵を送られたとおりに読む（2 × 1 ドット、濃さ 2 段階で「■□」）
	drcs := []byte{1, 0x41, 0x21, 1, 0x00, 0, 2, 1, 0x80}
	body := []byte{0x1B, 0x28, 0x20, 0x41, 0x21} // G0 を外字の集合 1 にして 0x21
	evs := newB24Decoder().decodePES(statementUnits([]byte{0x30}, drcs, []byte{0x20}, body))
	ev := evs[0]
	if ev.text != "〓" || ev.gaiji != 1 || ev.screen == nil {
		t.Fatalf("本文 %q・外字 %d", ev.text, ev.gaiji)
	}
	g := ev.screen.Chars[0].Glyph
	if g == nil || g.W != 2 || g.H != 1 || g.Alpha[0] != 255 || g.Alpha[1] != 0 {
		t.Errorf("外字の絵 %+v", g)
	}
}
