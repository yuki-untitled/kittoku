package captions

// 字幕（ARIB 字幕）の読み取り。録画から番組の字幕（第 1 言語）を探し、本文と表示の時刻を取り出す。
// 仕様: docs/spec/captions.md#読み取る字幕

import (
	"bufio"
	"fmt"
	"github.com/yuki-untitled/kittoku/core"
	"io"
	"os"
	"sort"
	"strings"
	"unicode"
)

// Caption は 1 つの字幕。時刻は秒（映像の最初のフレームが 0）。
type Caption struct {
	Start, End float64
	Text       string
	Gaiji      int            // 文字にできず「〓」に置き換えた外字の数
	Screen     *CaptionScreen // テレビと同じに描くための配置（仕様: docs/spec/captions.md#プレビューに重ねる）
}

const (
	stPrivateData   = 0x06
	tagStreamID     = 0x52 // stream_identifier_descriptor
	captionTagFirst = 0x30 // 字幕の component_tag は 0x30〜0x37（0x38〜 は文字スーパー）
	captionTagLast  = 0x37
)

// captionPID は、PMT から番組の字幕の PID を探す（無ければ -1）。
func captionPID(info *core.TSInfo, f *os.File) int {
	f.Seek(info.Origin, io.SeekStart)
	buf := make([]byte, info.PSize*20000)
	n, _ := io.ReadFull(f, buf)
	asm := &core.Section{}
	for i := 0; i+info.PSize <= n; i += info.PSize {
		o := i + info.Hdr
		if buf[o] != core.SyncByte || int(buf[o+1]&0x1F)<<8|int(buf[o+2]) != info.PMTPID {
			continue
		}
		if sec := asm.Feed(buf[o+1]&0x40 != 0, core.PayloadOf(buf, o)); sec != nil {
			return captionPIDInPMT(sec)
		}
	}
	return -1
}

func captionPIDInPMT(sec []byte) int {
	if len(sec) < 16 {
		return -1
	}
	end := min(3+(int(sec[1]&0x0F)<<8|int(sec[2]))-4, len(sec))
	pos := 12 + (int(sec[10]&0x0F)<<8 | int(sec[11]))
	best, bestTag := -1, 0x100
	for pos+5 <= end {
		st := sec[pos]
		pid := int(sec[pos+1]&0x1F)<<8 | int(sec[pos+2])
		esl := int(sec[pos+3]&0x0F)<<8 | int(sec[pos+4])
		d, de := pos+5, min(pos+5+esl, end)
		for d+2 <= de {
			tag, l := sec[d], int(sec[d+1])
			if st == stPrivateData && tag == tagStreamID && l >= 1 && d+2 < de {
				if ct := int(sec[d+2]); ct >= captionTagFirst && ct <= captionTagLast && ct < bestTag {
					best, bestTag = pid, ct
				}
			}
			d += 2 + l
		}
		pos += 5 + esl
	}
	return best
}

// ReadCaptions は、録画の番組の字幕を時刻順に返す。字幕が無ければ nil。
// 仕様: docs/spec/captions.md#読み取る字幕
func ReadCaptions(info *core.TSInfo, cancel func() bool) ([]Caption, error) {
	f, err := os.Open(info.Path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	pid := captionPID(info, f)
	if pid < 0 {
		return nil, nil
	}
	f.Seek(info.Origin, io.SeekStart)
	r := bufio.NewReaderSize(f, 4<<20)
	pkt := make([]byte, info.PSize)
	dec := newB24Decoder()
	var pes []byte
	var b captionBuilder
	flush := func() {
		if len(pes) == 0 {
			return
		}
		if pts, ok, data := core.ParsePES(pes); ok && len(pes) > 3 && pes[3] == 0xBD {
			t := float64(wrapDiff(pts, info.FirstPTS)) / 90000
			for _, ev := range dec.decodePES(data) {
				b.add(t, ev)
			}
		}
		pes = nil
	}
	for n := int64(0); ; n++ {
		if _, err := io.ReadFull(r, pkt); err != nil {
			break
		}
		if n%200000 == 0 && cancel != nil && cancel() {
			return nil, core.ErrCancel
		}
		o := info.Hdr
		if pkt[o] != core.SyncByte || int(pkt[o+1]&0x1F)<<8|int(pkt[o+2]) != pid {
			continue
		}
		pl := core.PayloadOf(pkt, o)
		if pkt[o+1]&0x40 != 0 {
			flush()
			pes = append(pes[:0:0], pl...)
		} else if pes != nil {
			pes = append(pes, pl...)
		}
	}
	flush()
	return b.finish(info.Duration), nil
}

// wrapDiff は、33 ビットで一周する PTS の差 a − b（−2^32〜2^32 に収める）。
func wrapDiff(a, b int64) int64 {
	d := (a - b) % (1 << 33)
	if d >= 1<<32 {
		d -= 1 << 33
	} else if d < -(1 << 32) {
		d += 1 << 33
	}
	return d
}

// captionEvent は、1 つの字幕文（データグループ）を読んだ結果。
type captionEvent struct {
	clear    bool    // 画面を消す指示があった
	text     string  // 表示する本文（"" なら無し）
	gaiji    int     // 「〓」に置き換えた外字の数
	duration float64 // 表示する長さの指定（秒。0 なら無し）
	screen   *CaptionScreen
}

// captionBuilder は、字幕文の並びから、始まりと終わりの時刻を持つ字幕を作る。
// 終わりは、画面を消す指示・次の字幕の始まり・表示する長さの指定のうち最も早い時刻。
type captionBuilder struct {
	out []Caption
	cur *Caption
}

func (b *captionBuilder) end(t float64) {
	if b.cur != nil {
		if b.cur.End == 0 || t < b.cur.End {
			b.cur.End = t
		}
		if b.cur.End > b.cur.Start {
			b.out = append(b.out, *b.cur)
		}
		b.cur = nil
	}
}

func (b *captionBuilder) add(t float64, ev captionEvent) {
	if ev.clear || ev.text != "" {
		b.end(t)
	}
	if ev.text != "" {
		c := Caption{Start: t, Text: ev.text, Gaiji: ev.gaiji, Screen: ev.screen}
		if ev.duration > 0 {
			c.End = t + ev.duration
		}
		b.cur = &c
	}
}

func (b *captionBuilder) finish(duration float64) []Caption {
	if b.cur != nil {
		end := duration
		if b.cur.End > 0 && b.cur.End < end {
			end = b.cur.End
		}
		b.cur.End = 0
		b.end(end)
	}
	sort.SliceStable(b.out, func(i, j int) bool { return b.out[i].Start < b.out[j].Start })
	return b.out
}

// CaptionAt は、時刻 t に表示されている字幕の番号（無ければ -1）。
func CaptionAt(cs []Caption, t float64) int {
	i := sort.Search(len(cs), func(i int) bool { return cs[i].Start > t }) - 1
	if i >= 0 && t < cs[i].End {
		return i
	}
	return -1
}

// ------------------------------------------------------------------
// SRT と検索
// ------------------------------------------------------------------

// WriteSRT は、字幕を SRT 形式で書く。offset 秒だけ前にずらす。
// 仕様: docs/spec/captions.md#コマンドライン
func WriteSRT(w io.Writer, cs []Caption) error {
	bw := bufio.NewWriter(w)
	for i, c := range cs {
		fmt.Fprintf(bw, "%d\n%s --> %s\n%s\n\n", i+1, srtTime(c.Start), srtTime(c.End), c.Text)
	}
	return bw.Flush()
}

func srtTime(t float64) string {
	ms := int64(t*1000 + 0.5)
	if ms < 0 {
		ms = 0
	}
	return fmt.Sprintf("%02d:%02d:%02d,%03d", ms/3600000, ms/60000%60, ms/1000%60, ms%1000)
}

// ClipCaptions は、字幕を時刻の区間 rs に合わせて切り出し、区間をつなげた時刻に直す。
// 区間の外の字幕は除き、境をまたぐ字幕は区間の中の部分だけにする。
// 仕様: docs/spec/captions.md#mp4-に字幕を残す
func ClipCaptions(cs []Caption, rs []core.TimeRange) []Caption {
	var out []Caption
	base := 0.0
	for _, r := range rs {
		for _, c := range cs {
			s, e := max(c.Start, r.Start), min(c.End, r.End)
			if e-s > 0.001 {
				c.Start, c.End = base+s-r.Start, base+e-r.Start
				out = append(out, c)
			}
		}
		base += r.End - r.Start
	}
	return out
}

// FoldForSearch は、検索のために、大文字・小文字、全角・半角、ひらがな・カタカナの違いをなくす。
// 仕様: docs/spec/captions.md#字幕の一覧から移動
func FoldForSearch(s string) string {
	var b strings.Builder
	rs := []rune(s)
	for i := 0; i < len(rs); i++ {
		r := rs[i]
		switch {
		case r >= 0xFF01 && r <= 0xFF5E: // 全角英数・記号 → 半角
			r -= 0xFEE0
		case r == 0x3000:
			r = ' '
		case r >= 0xFF66 && r <= 0xFF9D: // 半角カタカナ → 全角（濁点・半濁点も合わせる）
			k := halfKana[r-0xFF66]
			if i+1 < len(rs) && (rs[i+1] == 0xFF9E || rs[i+1] == 0xFF9F) {
				if rs[i+1] == 0xFF9E && strings.ContainsRune("カキクケコサシスセソタチツテトハヒフヘホ", k) {
					k++
					i++
				} else if rs[i+1] == 0xFF9F && strings.ContainsRune("ハヒフヘホ", k) {
					k += 2
					i++
				} else if rs[i+1] == 0xFF9E && k == 'ウ' {
					k = 'ヴ'
					i++
				}
			}
			r = k
		}
		if r >= 0x30A1 && r <= 0x30F6 { // カタカナ → ひらがな
			r -= 0x60
		}
		b.WriteRune(unicode.ToLower(r))
	}
	return b.String()
}

var halfKana = []rune("ヲァィゥェォャュョッーアイウエオカキクケコサシスセソタチツテトナニヌネノハヒフヘホマミムメモヤユヨラリルレロワン")
