package captions

// ARIB 字幕の 8 単位符号（ARIB STD-B24 第 1 編 第 2 部）を読み、本文と、テレビと同じに描くための配置を作る。
// libaribcaption（https://github.com/xqq/libaribcaption、MIT ライセンス）の decoder_impl.cpp の決まりを Go に移したもの。
// 著作権表示とライセンス文は arib_tables.go にある。
// 仕様: docs/spec/captions.md#読み取る字幕
// 仕様: docs/spec/captions.md#プレビューに重ねる

import (
	"crypto/md5"
	"encoding/hex"
	"math"
	"strings"
	"unicode"
)

// CaptionScreen は、1 つの字幕をテレビと同じに描くための配置。座標は字幕の画面（PlaneW × PlaneH ドット）のもの。
type CaptionScreen struct {
	PlaneW, PlaneH int
	Chars          []CaptionChar
}

// CaptionChar は、字幕の 1 文字。X・Y・W・H は文字の枠（文字の間隔を含む）。
// 文字そのものは、枠の中の (GX, GY) から GW × GH の大きさに描く。
type CaptionChar struct {
	X, Y, W, H     int
	GX, GY, GW, GH float64
	Text           string     // 描く文字（外字の絵を描くときは ""）
	Glyph          *DRCSGlyph // 外字の絵（無ければ nil）
	FG, BG         [4]uint8   // 文字の色と背景の色（R・G・B・不透明度）
	Stroke         [4]uint8   // 縁取りの色（不透明度 0 なら縁取りなし）
	Underline      bool
	Enclosure      uint8 // 囲み（1: 下・2: 右・4: 上・8: 左）
	Ruby           bool  // ルビ
}

// DRCSGlyph は、外字の絵。Alpha は左上から 1 ドット 1 バイトの濃さ（0〜255）。
type DRCSGlyph struct {
	W, H  int
	Alpha []byte
	alt   rune // 同じ意味の文字（無ければ 0）
}

type gset int

const (
	gsNone gset = iota
	gsKanji
	gsAlnum
	gsHiragana
	gsKatakana
	gsJISX0201
	gsAddSym
	gsMacro
	gsDRCS
	gsMosaic
)

type gentry struct {
	set   gset
	bytes int
	drcs  int // 外字の集合の番号（0〜15）
}

var gByF = map[byte]gentry{
	0x42: {gsKanji, 2, 0}, 0x39: {gsKanji, 2, 0}, 0x3a: {gsKanji, 2, 0}, 0x3b: {gsAddSym, 2, 0},
	0x4a: {gsAlnum, 1, 0}, 0x36: {gsAlnum, 1, 0},
	0x30: {gsHiragana, 1, 0}, 0x37: {gsHiragana, 1, 0},
	0x31: {gsKatakana, 1, 0}, 0x38: {gsKatakana, 1, 0},
	0x49: {gsJISX0201, 1, 0},
	0x32: {gsMosaic, 1, 0}, 0x33: {gsMosaic, 1, 0}, 0x34: {gsMosaic, 1, 0}, 0x35: {gsMosaic, 1, 0},
}

type b24Decoder struct {
	g      [4]gentry
	gl, gr int
	drcs   [16]map[int]*DRCSGlyph // 外字の集合ごとの絵（字幕管理・字幕文で送られる）

	// 書式（SWF・SDF・SDP・SSM・SHS・SVS）
	swf                  int
	planeW, planeH       int
	areaX, areaY         int
	areaW, areaH         int
	charW, charH         int
	hSpace, vSpace       int
	hScale, vScale       float64
	posX, posY           int
	posInit, pendingWrap bool

	palette        int
	fg, bg, stroke [4]uint8
	underline      bool
	enclosure      uint8

	// 1 つの字幕文の結果
	text  []rune
	chars []CaptionChar
	gaiji int
	wait  float64
	clear bool
	lastY int
}

func newB24Decoder() *b24Decoder {
	d := &b24Decoder{swf: 7}
	for i := range d.drcs {
		d.drcs[i] = map[int]*DRCSGlyph{}
	}
	d.reset()
	return d
}

// reset は、初期状態（G0 漢字・G1 英数・G2 ひらがな・G3 マクロ、GL=G0・GR=G2、書式・位置・色）に戻す。
func (d *b24Decoder) reset() {
	d.g = [4]gentry{{gsKanji, 2, 0}, {gsAlnum, 1, 0}, {gsHiragana, 1, 0}, {gsMacro, 1, 0}}
	d.gl, d.gr = 0, 2
	d.resetFormat()
	d.areaX, d.areaY = 0, 0
	d.posInit, d.posX, d.posY, d.pendingWrap = false, 0, 0, false
	d.hScale, d.vScale = 1, 1
	d.underline, d.enclosure = false, 0
	d.stroke = [4]uint8{}
	d.palette = 0
	d.fg, d.bg = aribCLUT[0][7], aribCLUT[0][8]
}

// resetFormat は、書式（SWF）に応じた字幕の画面の大きさ・文字の大きさ・間隔にする。
func (d *b24Decoder) resetFormat() {
	d.charW, d.charH = 36, 36
	switch d.swf {
	case 5: // 1920 × 1080 横書き
		d.planeW, d.planeH, d.hSpace, d.vSpace = 1920, 1080, 4, 24
	case 8: // 960 × 540 縦書き
		d.planeW, d.planeH, d.hSpace, d.vSpace = 960, 540, 12, 24
	case 9: // 720 × 480 横書き
		d.planeW, d.planeH, d.hSpace, d.vSpace = 720, 480, 4, 16
	case 10: // 720 × 480 縦書き
		d.planeW, d.planeH, d.hSpace, d.vSpace = 720, 480, 8, 24
	default: // 7: 960 × 540 横書き
		d.planeW, d.planeH, d.hSpace, d.vSpace = 960, 540, 4, 24
	}
	d.areaW, d.areaH = d.planeW, d.planeH
}

func (d *b24Decoder) sectionW() int { return int(math.Floor(float64(d.charW+d.hSpace) * d.hScale)) }
func (d *b24Decoder) sectionH() int { return int(math.Floor(float64(d.charH+d.vSpace) * d.vScale)) }
func (d *b24Decoder) middle() bool  { return math.Abs(d.hScale*2-d.vScale) < 0.01 }
func (d *b24Decoder) small() bool   { return d.hScale == 0.5 && d.vScale == 0.5 }

// ruby は、ルビを書いている状態か（小型、または 18 ドットの文字）。
func (d *b24Decoder) ruby() bool { return d.small() || (d.charW == 18 && d.charH == 18) }

func (d *b24Decoder) setPos(x, y int) {
	d.posInit, d.pendingWrap = true, false
	d.posX = d.areaX + x*d.sectionW()
	d.posY = d.areaY + (y+1)*d.sectionH()
}

func (d *b24Decoder) setPosDot(x, y int) {
	d.posInit, d.pendingWrap = true, false
	d.posX, d.posY = x, y
}

func (d *b24Decoder) applyWrap() {
	if d.pendingWrap {
		d.pendingWrap = false
		d.posX = d.areaX
		d.move(0, 1)
	}
}

// move は、現在の位置を x 文字・y 行だけ動かす（表示領域の端で折り返す）。
func (d *b24Decoder) move(x, y int) {
	if d.posX < 0 || d.posY < 0 || !d.posInit {
		d.setPos(0, 0)
	}
	d.applyWrap()
	sw, sh := max(d.sectionW(), 1), max(d.sectionH(), 1)
	for ; x < 0; x++ {
		d.posX -= sw
		if d.posX < d.areaX {
			d.posX = d.areaX + d.areaW - sw
			y--
		}
	}
	for ; x > 0; x-- {
		d.posX += sw
		if d.posX >= d.areaX+d.areaW {
			if x == 1 {
				d.pendingWrap = true // 行の終わり: 次の文字か移動で折り返す
				break
			}
			d.posX = d.areaX
			y++
		}
	}
	for ; y < 0; y++ {
		d.posY -= sh
		if d.posY < d.areaY {
			d.posY = d.areaY + d.areaH
		}
	}
	for ; y > 0; y-- {
		d.posY += sh
		if d.posY > d.areaY+d.areaH {
			d.posY = d.areaY + sh
		}
	}
}

func (d *b24Decoder) newlinePos() {
	if d.posX < 0 || d.posY < 0 || !d.posInit {
		d.setPos(0, 0)
	}
	d.pendingWrap = false
	d.posX = d.areaX
	d.move(0, 1)
}

// decodePES は、字幕の PES のデータ部を読み、第 1 言語の字幕文を返す。
func (d *b24Decoder) decodePES(data []byte) []captionEvent {
	if len(data) < 3 || data[0] != 0x80 || data[1] != 0xFF {
		return nil
	}
	p := 3 + int(data[2]&0x0F)
	if p+5 > len(data) {
		return nil
	}
	id := data[p] >> 2
	size := int(data[p+3])<<8 | int(data[p+4])
	body := data[p+5:]
	if size > len(body) {
		return nil
	}
	body = body[:size]
	switch id & 0x0F {
	case 0:
		d.management(body)
		return nil
	case 1: // 第 1 言語
		return d.statement(body)
	}
	return nil
}

// management は、字幕管理データ: 第 1 言語の書式を読み、初期化する。外字の定義があれば読む。
func (d *b24Decoder) management(b []byte) {
	if len(b) < 2 {
		return
	}
	p := 1
	if b[0]>>6 == 2 {
		p += 5
	}
	if p >= len(b) {
		return
	}
	n := int(b[p])
	p++
	for i := 0; i < n && p+5 <= len(b); i++ {
		tag := b[p] >> 5
		dmf := b[p] & 0x0F
		p++
		if dmf == 0x0C || dmf == 0x0D || dmf == 0x0E {
			p++
		}
		if p+4 > len(b) {
			return
		}
		format := int(b[p+3] >> 4)
		p += 4
		if tag == 0 && format > 0 {
			d.swf = format - 1
		}
	}
	d.reset()
	if p+3 <= len(b) {
		loop := int(b[p])<<16 | int(b[p+1])<<8 | int(b[p+2])
		d.units(b[p+3 : min(p+3+loop, len(b))])
	}
}

func (d *b24Decoder) statement(b []byte) []captionEvent {
	if len(b) < 4 {
		return nil
	}
	p := 1
	if tmd := b[0] >> 6; tmd == 1 || tmd == 2 {
		p += 5
	}
	if p+3 > len(b) {
		return nil
	}
	loop := int(b[p])<<16 | int(b[p+1])<<8 | int(b[p+2])
	p += 3
	d.text, d.chars, d.gaiji, d.wait, d.clear, d.lastY = d.text[:0], nil, 0, 0, false, -1
	d.units(b[p:min(p+loop, len(b))])
	ev := captionEvent{clear: d.clear, text: cleanCaption(string(d.text)), gaiji: d.gaiji, duration: d.wait}
	if len(d.chars) > 0 {
		ev.screen = &CaptionScreen{PlaneW: d.planeW, PlaneH: d.planeH, Chars: d.chars}
	}
	return []captionEvent{ev}
}

func (d *b24Decoder) units(u []byte) {
	for q := 0; q+5 <= len(u); {
		if u[q] != 0x1F {
			return
		}
		param := u[q+1]
		n := int(u[q+2])<<16 | int(u[q+3])<<8 | int(u[q+4])
		if q+5+n > len(u) {
			return
		}
		switch param {
		case 0x20: // 本文
			d.body(u[q+5 : q+5+n])
		case 0x30, 0x31: // 外字（1 バイト・2 バイト）
			d.parseDRCS(u[q+5:q+5+n], int(param-0x2F))
		}
		q += 5 + n
	}
}

// cleanCaption は、行の前後の空白と、空の行を除く。
func cleanCaption(s string) string {
	var lines []string
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimFunc(l, unicode.IsSpace); l != "" {
			lines = append(lines, l)
		}
	}
	return strings.Join(lines, "\n")
}

func (d *b24Decoder) body(b []byte) {
	for i := 0; i < len(b); {
		n := d.code(b, i, 0)
		if n <= 0 {
			return
		}
		i += n
	}
}

// code は、b[i] からの 1 つの符号を処理し、使ったバイト数を返す。depth はマクロの入れ子の深さ。
func (d *b24Decoder) code(b []byte, i, depth int) int {
	c := b[i]
	switch {
	case c == 0x20: // SP
		if d.middle() {
			d.push(" ", nil)
		} else {
			d.push("　", nil)
		}
		return 1
	case c < 0x20:
		return d.c0(b, i, depth)
	case c < 0x7F:
		return d.glyph(b, i, d.g[d.gl], depth)
	case c <= 0xA0:
		return d.c1(b, i)
	case c < 0xFF:
		return d.glyph(b, i, d.g[d.gr], depth)
	}
	return 1
}

func (d *b24Decoder) c0(b []byte, i, depth int) int {
	rest := len(b) - i
	switch b[i] {
	case 0x08: // APB
		d.move(-1, 0)
	case 0x09: // APF
		d.move(1, 0)
	case 0x0A: // APD
		d.move(0, 1)
	case 0x0B: // APU
		d.move(0, -1)
	case 0x0C: // CS: 画面を消す
		d.clear = true
		d.text, d.chars, d.lastY = d.text[:0], nil, -1
		d.reset()
	case 0x0D: // APR: 改行
		d.text = append(d.text, '\n')
		d.newlinePos()
	case 0x0E: // LS1
		d.gl = 1
	case 0x0F: // LS0
		d.gl = 0
	case 0x16: // PAPF
		if rest < 2 {
			return -1
		}
		d.move(int(b[i+1]&0x3F), 0)
		return 2
	case 0x19, 0x1D: // SS2・SS3
		if rest < 2 {
			return -1
		}
		g := 2
		if b[i] == 0x1D {
			g = 3
		}
		n := d.glyph(b, i+1, d.g[g], depth)
		if n <= 0 {
			return -1
		}
		return 1 + n
	case 0x1B: // ESC
		return d.esc(b, i)
	case 0x1C: // APS
		if rest < 3 {
			return -1
		}
		d.setPos(int(b[i+2]&0x3F), int(b[i+1]&0x3F))
		return 3
	}
	return 1
}

func (d *b24Decoder) esc(b []byte, i int) int {
	rest := len(b) - i
	if rest < 2 {
		return -1
	}
	switch b[i+1] {
	case 0x6E:
		d.gl = 2
		return 2
	case 0x6F:
		d.gl = 3
		return 2
	case 0x7E:
		d.gr = 1
		return 2
	case 0x7D:
		d.gr = 2
		return 2
	case 0x7C:
		d.gr = 3
		return 2
	case 0x24: // 2 バイトの集合
		if rest < 3 {
			return -1
		}
		if x := b[i+2]; x >= 0x28 && x <= 0x2B {
			if rest < 4 {
				return -1
			}
			if b[i+3] == 0x20 { // 2 バイトの外字（DRCS-0）
				if rest < 5 {
					return -1
				}
				d.g[x-0x28] = drcsSet(b[i+4], 2)
				return 5
			}
			d.g[x-0x28] = setOf(b[i+3], 2)
			return 4
		}
		d.g[0] = setOf(b[i+2], 2)
		return 3
	case 0x28, 0x29, 0x2A, 0x2B: // 1 バイトの集合
		if rest < 3 {
			return -1
		}
		g := b[i+1] - 0x28
		if b[i+2] == 0x20 {
			if rest < 4 {
				return -1
			}
			d.g[g] = drcsSet(b[i+3], 1)
			return 4
		}
		d.g[g] = setOf(b[i+2], 1)
		return 3
	}
	return 2
}

func setOf(f byte, bytes int) gentry {
	if e, ok := gByF[f]; ok {
		return e
	}
	return gentry{gsNone, bytes, 0}
}

func drcsSet(f byte, bytes int) gentry {
	switch {
	case f == 0x70:
		return gentry{gsMacro, 1, 0}
	case f >= 0x40 && f <= 0x4F:
		return gentry{gsDRCS, bytes, int(f - 0x40)}
	}
	return gentry{gsNone, bytes, 0}
}

func (d *b24Decoder) setColor(idx int, back bool) {
	c := aribCLUT[d.palette&7][idx&15]
	if back {
		d.bg = c
	} else {
		d.fg = c
	}
}

func (d *b24Decoder) c1(b []byte, i int) int {
	rest := len(b) - i
	need := func(n int) int {
		if rest < n {
			return -1
		}
		return n
	}
	switch c := b[i]; c {
	case 0x80, 0x81, 0x82, 0x83, 0x84, 0x85, 0x86, 0x87: // 文字の色（黒・赤・緑・黄・青・赤紫・水色・白）
		d.setColor(int(c-0x80), false)
		return 1
	case 0x88: // SSZ: 小型
		d.hScale, d.vScale = 0.5, 0.5
		return 1
	case 0x89: // MSZ: 中型
		d.hScale, d.vScale = 0.5, 1
		return 1
	case 0x8A: // NSZ: 標準
		d.hScale, d.vScale = 1, 1
		return 1
	case 0x8B: // SZX: 縦・横 2 倍
		if rest < 2 {
			return -1
		}
		switch b[i+1] {
		case 0x41:
			d.vScale = 2
		case 0x44:
			d.hScale = 2
		case 0x45:
			d.hScale, d.vScale = 2, 2
		}
		return 2
	case 0x90: // COL: 色
		if rest < 2 {
			return -1
		}
		if b[i+1] == 0x20 {
			if rest < 3 {
				return -1
			}
			d.palette = int(b[i+2] & 7)
			return 3
		}
		switch p := b[i+1]; p & 0xF0 {
		case 0x40:
			d.setColor(int(p&0x0F), false)
		case 0x50:
			d.setColor(int(p&0x0F), true)
		}
		return 2
	case 0x92: // CDC
		if rest >= 2 && b[i+1] == 0x20 {
			return need(3)
		}
		return need(2)
	case 0x91, 0x93, 0x94, 0x98: // FLC・POL・WMM・RPC
		return need(2)
	case 0x97: // HLC: 囲み
		if rest < 2 {
			return -1
		}
		d.enclosure = b[i+1] & 0x0F
		return 2
	case 0x99: // SPL: 下線の終わり
		d.underline = false
		return 1
	case 0x9A: // STL: 下線の始まり
		d.underline = true
		return 1
	case 0x9D: // TIME
		if rest < 3 {
			return -1
		}
		if b[i+1] == 0x20 { // 表示する長さ（0.1 秒単位）
			d.wait += float64(b[i+2]&0x3F) / 10
		}
		return 3
	case 0x9B: // CSI
		return d.csi(b, i)
	case 0x95: // MACRO の定義: 終わり（MACRO 0x4F）まで読み飛ばす
		for j := i + 1; j+1 < len(b); j++ {
			if b[j] == 0x95 && b[j+1] == 0x4F {
				return j + 2 - i
			}
		}
		return -1
	}
	return 1
}

// csi は、CSI の制御（書式・表示の位置と大きさ・文字の大きさと間隔・位置・縁取り）。
func (d *b24Decoder) csi(b []byte, i int) int {
	ps := []int{0}
	for j := i + 1; j < len(b); j++ {
		switch c := b[j]; {
		case c >= 0x30 && c <= 0x39:
			ps[len(ps)-1] = ps[len(ps)-1]*10 + int(c-0x30)
		case c == 0x3B:
			ps = append(ps, 0)
		case c == 0x20:
			if j+1 >= len(b) {
				return -1
			}
			p1 := ps[0]
			p2 := 0
			if len(ps) > 1 {
				p2 = ps[1]
			}
			switch b[j+1] {
			case 0x53: // SWF
				d.swf = p1
				d.resetFormat()
			case 0x56: // SDF: 表示領域の大きさ
				d.areaW, d.areaH = p1, p2
			case 0x5F: // SDP: 表示領域の位置
				d.areaX = p1
				if len(ps) > 1 {
					d.areaY = p2
				}
				if !d.posInit {
					d.setPos(0, 0)
				}
			case 0x57: // SSM: 文字の大きさ
				d.charW, d.charH = p1, p2
			case 0x58: // SHS: 文字の間隔
				d.hSpace = p1
			case 0x59: // SVS: 行の間隔
				d.vSpace = p1
			case 0x61: // ACPS: 位置（ドット）
				d.setPosDot(p1, p2)
			case 0x63: // ORN: 縁取り
				if p1 == 0 {
					d.stroke = [4]uint8{}
				} else if p1 == 1 && len(ps) > 1 && p2/100 < 8 && p2%100 < 16 {
					d.stroke = aribCLUT[p2/100][p2%100]
				}
			}
			return j + 2 - i
		}
	}
	return -1
}

// push は、文字（外字なら g）を 1 つ置き、本文にも加える（ルビは本文に入れない）。
func (d *b24Decoder) push(s string, g *DRCSGlyph) {
	d.applyWrap()
	if !d.posInit {
		d.setPos(0, 0)
	}
	ruby := d.ruby()
	sw, sh := d.sectionW(), d.sectionH()
	y := d.posY - sh
	if !ruby {
		if d.lastY >= 0 && y != d.lastY {
			d.text = append(d.text, '\n') // 行が変われば改行
		}
		d.lastY = y
		switch {
		case g == nil:
			d.text = append(d.text, []rune(s)...)
		case g.alt != 0:
			d.text = append(d.text, g.alt)
		default:
			d.text = append(d.text, '〓')
			d.gaiji++
		}
	}
	ch := CaptionChar{
		X: d.posX, Y: y, W: sw, H: sh,
		GX:   float64(d.hSpace) * d.hScale / 2,
		GY:   float64(d.vSpace) * d.vScale / 2,
		GW:   float64(d.charW) * d.hScale,
		GH:   float64(d.charH) * d.vScale,
		Text: s, Glyph: g, FG: d.fg, BG: d.bg, Stroke: d.stroke,
		Underline: d.underline, Enclosure: d.enclosure, Ruby: ruby,
	}
	if g != nil && g.W == 0 {
		ch.Text, ch.Glyph = "〓", nil // 絵の届いていない外字
	}
	d.chars = append(d.chars, ch)
	d.move(1, 0)
}

// glyph は、集合 e の文字を 1 つ出す。
func (d *b24Decoder) glyph(b []byte, i int, e gentry, depth int) int {
	if len(b)-i < e.bytes {
		return -1
	}
	c1 := int(b[i] & 0x7F)
	if c1 < 0x21 || c1 > 0x7E {
		return e.bytes
	}
	c2 := 0
	if e.bytes == 2 {
		if c2 = int(b[i+1] & 0x7F); c2 < 0x21 || c2 > 0x7E {
			return 2
		}
	}
	mid := d.middle()
	var r rune
	switch e.set {
	case gsKanji, gsAddSym:
		ku, ten := c1-0x21, c2-0x21
		if ku < 84 {
			r = aribKanji[ku*94+ten]
			if mid && (r == 0x3000 || (r >= 0xFF01 && r <= 0xFF5E)) {
				r = (r & 0xFF) + 0x20
			}
		} else if idx := (ku-84)*94 + ten; idx < len(aribAddSym) {
			r = aribAddSym[idx]
		}
	case gsAlnum:
		r = aribAlnumFull[c1-0x21]
		if mid {
			r = aribAlnumHalf[c1-0x21]
		}
	case gsHiragana:
		r = aribHiragana[c1-0x21] // 中型でも、日本語の句読点は全角のまま（読みやすさのため）
	case gsKatakana:
		r = aribKatakana[c1-0x21]
	case gsJISX0201:
		r = aribJISX0201[c1-0x21]
	case gsMacro:
		if c1 >= 0x60 && c1 <= 0x6F && depth < 2 {
			m := aribMacros[c1&0x0F]
			for j := 0; j < len(m); {
				n := d.code(m, j, depth+1)
				if n <= 0 {
					break
				}
				j += n
			}
		}
		return e.bytes
	case gsDRCS:
		key := c1
		if e.bytes == 2 {
			key = c1<<8 | c2
		}
		g := d.drcs[e.drcs][key]
		if g == nil {
			g = &DRCSGlyph{} // 絵の届いていない外字
		}
		d.push("", g)
		return e.bytes
	default:
		return e.bytes
	}
	if r != 0 {
		d.push(string(r), nil)
	}
	return e.bytes
}

// parseDRCS は、外字の定義（絵）を読む。bytes は 1（1 バイトの外字）か 2（2 バイトの外字）。
func (d *b24Decoder) parseDRCS(b []byte, bytes int) {
	if len(b) < 1 {
		return
	}
	n, p := int(b[0]), 1
	for i := 0; i < n && p+3 <= len(b); i++ {
		code := int(b[p])<<8 | int(b[p+1])
		fonts := int(b[p+2])
		p += 3
		for j := 0; j < fonts && p+1 <= len(b); j++ {
			mode := b[p] & 0x0F
			p++
			if mode > 1 { // 幾何図形: 読み飛ばす
				if p+4 > len(b) {
					return
				}
				p += 4 + (int(b[p+2])<<8 | int(b[p+3]))
				continue
			}
			if p+3 > len(b) {
				return
			}
			depth, w, h := int(b[p])+2, int(b[p+1]), int(b[p+2])
			p += 3
			bits := 0
			for v := depth - 1; v > 0; v >>= 1 {
				bits++
			}
			size := (w*h*bits + 7) / 8
			if depth < 2 || p+size > len(b) {
				return
			}
			raw := b[p : p+size]
			p += size
			g := &DRCSGlyph{W: w, H: h, Alpha: make([]byte, w*h), alt: drcsAlt(raw, w, h, depth)}
			for k := 0; k < w*h; k++ {
				v := 0
				for t := 0; t < bits; t++ {
					bit := k*bits + t
					v = v<<1 | int(raw[bit/8]>>(7-bit%8)&1)
				}
				g.Alpha[k] = byte(min(255, v*255/(depth-1)))
			}
			if bytes == 1 {
				set := (code >> 8) & 0x0F
				d.drcs[set][code&0x7F] = g
			} else {
				key := code
				if key < 0xEC00 || key > 0xF8FF {
					key &= 0x7F7F
				}
				d.drcs[0][key] = g
			}
		}
	}
}

// drcsAlt は、よく使われる外字の形なら、同じ意味の文字を返す（無ければ 0）。
// 形は絵のデータの MD5 で見分ける。送り方による小さな違い（拡大・左右のずれ）も試す。
func drcsAlt(raw []byte, w, h, depth int) rune {
	if r, ok := aribDRCSAlt[md5hex(raw)]; ok {
		return r
	}
	for v := 1; v <= 3; v++ {
		if s := drcsVariant(raw, w, h, depth, v); s != "" {
			if r, ok := aribDRCSAlt[s]; ok {
				return r
			}
		}
	}
	return 0
}

func md5hex(b []byte) string {
	s := md5.Sum(b)
	return hex.EncodeToString(s[:])
}

func drcsVariant(px []byte, w, h, depth, v int) string {
	switch {
	case depth == 2 && w == 16 && h == 18: // C プロファイル: 2 倍にして 36 × 36 の左・中・右に置く
		var buf [36 * 36 / 4]byte
		for y := 0; y < 18; y++ {
			for x, i := 0, 36*y+v-1; x < 16; x, i = x+1, i+1 {
				pixel := (px[2*y+(x>>3)] >> (7 - (x & 7))) & 1
				pb := i >> 1
				if i&1 == 0 {
					buf[pb] = (pixel * 15) << 4
				} else {
					buf[pb] |= pixel * 15
				}
				buf[9+pb] = buf[pb]
			}
		}
		return md5hex(buf[:])
	case v <= 2 && depth == 4 && w >= 4 && w <= 36 && w%2 == 0 && h >= 1 && h <= 36: // A プロファイル: 左右に 2 ドットずらす
		hw := w / 2
		n := hw * h
		buf := make([]byte, 36*36/4)
		buf[0], buf[(n-1)/2] = 0, 0
		j := -1
		if v == 1 {
			j = 1
		}
		for i := 0; i < n; i, j = i+1, j+1 {
			two := (px[i>>1] >> (4 - (i&1)*4)) & 15
			if v == 1 {
				if j%hw == 0 {
					if two != 0 {
						return ""
					}
					if j == n {
						continue
					}
				}
			} else if i%hw == 0 {
				if two != 0 {
					return ""
				}
				if i == 0 {
					continue
				}
			}
			pb := j >> 1
			if pb < 0 || pb >= len(buf) {
				continue
			}
			if j&1 == 0 {
				buf[pb] = two << 4
			} else {
				buf[pb] |= two
			}
		}
		return md5hex(buf[:(n+1)/2])
	}
	return ""
}
