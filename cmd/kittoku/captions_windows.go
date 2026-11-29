package main

// 字幕（Windows 版）: プレビューに重ねる表示、区間リストと切り替える字幕の一覧と検索、「表示」メニューの切り替え。
// 仕様: docs/spec/captions.md

import (
	"math"
	"strings"
	"syscall"
	"unsafe"

	"github.com/yuki-untitled/kittoku/core"
	"github.com/yuki-untitled/kittoku/i18n"
)

var (
	msimg32              = syscall.NewLazyDLL("msimg32.dll")
	pAlphaBlend          = msimg32.NewProc("AlphaBlend")
	pCreateDIBSection    = gdi32.NewProc("CreateDIBSection")
	pGetWindowTextW      = user32.NewProc("GetWindowTextW")
	pGetWindowTextLength = user32.NewProc("GetWindowTextLengthW")
)

func getText(h uintptr) string {
	n := int(call(pGetWindowTextLength, h))
	if n <= 0 {
		return ""
	}
	buf := make([]uint16, n+1)
	call(pGetWindowTextW, h, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	return syscall.UTF16ToString(buf)
}

const (
	bsPushLike   = 0x1000
	lbsNotify    = 0x0001
	enChange     = 0x0300
	lbnSelChange = 1
	esAutoHScrl  = 0x0080
)

// createCaptionControls は、「区間」「字幕」のタブ（押しボタン型のラジオ）、検索欄、字幕の一覧を作る。
func (a *App) createCaptionControls() {
	a.btn[idTabSegs] = a.mk("BUTTON", "", bsAutoRadio|bsPushLike|wsGroup|wsTabStop, idTabSegs)
	a.btn[idTabCaps] = a.mk("BUTTON", "", bsAutoRadio|bsPushLike, idTabCaps)
	sendMsg(a.btn[idTabSegs], bmSetCheck, 1, 0)
	a.edSearch = a.mk("EDIT", "", wsBorder|wsTabStop|esAutoHScrl, idCapSearch)
	a.capList = a.mk("LISTBOX", "", wsBorder|wsVScroll|lbsNoIntHeight|lbsNotify, idCapList)
	a.showCaptionTab(false)
}

func (a *App) applyCaptionTexts() {
	setText(a.btn[idTabSegs], i18n.T("tab.segments"))
	setText(a.btn[idTabCaps], i18n.T("tab.captions"))
	call(pSendMessageW, a.edSearch, 0x1501 /* EM_SETCUEBANNER */, 1, uintptr(unsafe.Pointer(w16(i18n.T("captions.search")))))
	a.refreshCaptionList()
}

// showCaptionTab は、区間リストと字幕の一覧を切り替える。
// 仕様: docs/spec/captions.md#字幕の一覧から移動
func (a *App) showCaptionTab(caps bool) {
	a.capTab = caps
	on, off := uintptr(5), uintptr(0) // SW_SHOW / SW_HIDE
	if !caps {
		on, off = off, on
	}
	for _, h := range []uintptr{a.capList, a.edSearch} {
		call(pShowWindow, h, on)
	}
	for _, h := range []uintptr{a.list, a.btn[idDelSeg], a.btn[idClrSeg]} {
		call(pShowWindow, h, off)
	}
	c, s := uintptr(0), uintptr(1)
	if caps {
		c, s = 1, 0
	}
	sendMsg(a.btn[idTabCaps], bmSetCheck, c, 0)
	sendMsg(a.btn[idTabSegs], bmSetCheck, s, 0)
}

// loadCaptions は、開いた録画の字幕を裏で読む（ファイルを開く時間を延ばさないため）。
// 仕様: docs/spec/captions.md#制約関連機能
func (a *App) loadCaptions() {
	info := a.info
	a.captions, a.capLoaded = nil, false
	a.refreshCaptionList()
	go func() {
		cs, err := core.ReadCaptions(info, nil)
		a.post(func() {
			if a.info != info {
				return // 読んでいる間に別のファイルを開いた
			}
			if err == nil {
				a.captions = cs
			}
			a.capLoaded = true
			a.refreshCaptionList()
			a.invalidate()
		})
	}()
}

// refreshCaptionList は、検索欄の文字を含む字幕で一覧を作り直す。
func (a *App) refreshCaptionList() {
	sendMsg(a.capList, lbResetContent, 0, 0)
	a.capRows = nil
	if a.info == nil {
		return
	}
	if a.capLoaded && len(a.captions) == 0 {
		call(pSendMessageW, a.capList, lbAddString, 0, uintptr(unsafe.Pointer(w16(i18n.T("captions.none")))))
		return
	}
	q := strings.TrimSpace(core.FoldForSearch(getText(a.edSearch)))
	for i, c := range a.captions {
		if q != "" && !containsFold(c.Text, q) {
			continue
		}
		a.capRows = append(a.capRows, i)
		line := core.FmtTime(c.Start) + "  " + strings.ReplaceAll(c.Text, "\n", " ")
		call(pSendMessageW, a.capList, lbAddString, 0, uintptr(unsafe.Pointer(w16(line))))
	}
	a.syncCaptionSel()
}

func containsFold(text, foldedQuery string) bool {
	return strings.Contains(core.FoldForSearch(text), foldedQuery)
}

// syncCaptionSel は、現在位置の字幕を一覧で選んだ状態にする（強調）。選び直しの通知は来ないので移動はしない。
func (a *App) syncCaptionSel() {
	cur := a.captionIndex()
	row := -1
	for r, i := range a.capRows {
		if i == cur {
			row = r
			break
		}
	}
	sendMsg(a.capList, lbSetCurSel, uintptr(row), 0)
}

// onCaptionSelect は、一覧の字幕を選んだとき、その開始時刻に最も近い位置へ移る。
func (a *App) onCaptionSelect() {
	r := int(int32(sendMsg(a.capList, lbGetCurSel, 0, 0)))
	if r < 0 || r >= len(a.capRows) || !a.need() {
		return
	}
	a.goTo(a.nearestPos(a.captions[a.capRows[r]].Start))
}

// captionIndex は、現在位置の時刻に表示されている字幕の番号（無ければ -1）。
func (a *App) captionIndex() int {
	if !a.need() {
		return -1
	}
	return core.CaptionAt(a.captions, a.posT(a.cur))
}

// drawCaption は、現在位置の字幕を、テレビと同じ見た目（位置・大きさ・色・背景・ルビ・外字の絵）でプレビューに重ねる。
// 字幕の画面は、映像の表示されている範囲に合わせて拡大・縮小する。ffmpeg が無くてプレビューが出ないときも出す。
// 仕様: docs/spec/captions.md#プレビューに重ねる
func (a *App) drawCaption(dc uintptr) {
	i := a.captionIndex()
	if !a.showCaptions || i < 0 || a.captions[i].Screen == nil {
		return
	}
	sc := a.captions[i].Screen
	v := a.videoRect()
	sx := float64(v.Right-v.Left) / float64(sc.PlaneW)
	sy := float64(v.Bottom-v.Top) / float64(sc.PlaneH)
	X := func(x float64) int32 { return v.Left + int32(math.Round(x*sx)) }
	Y := func(y float64) int32 { return v.Top + int32(math.Round(y*sy)) }
	for _, c := range sc.Chars {
		box := RECT{X(float64(c.X)), Y(float64(c.Y)), X(float64(c.X + c.W)), Y(float64(c.Y + c.H))}
		if c.BG[3] > 0 {
			fillAlpha(dc, box, c.BG)
		}
		g := RECT{X(float64(c.X) + c.GX), Y(float64(c.Y) + c.GY), X(float64(c.X) + c.GX + c.GW), Y(float64(c.Y) + c.GY + c.GH)}
		switch {
		case c.Glyph != nil:
			drawGlyph(dc, c.Glyph, g, c.FG)
		case c.Text != "":
			a.drawCapText(dc, c.Text, g, c.FG, c.Stroke)
		}
		line := max(int32(1), int32(math.Round(sy)))
		if c.Underline {
			fillAlpha(dc, RECT{box.Left, box.Bottom - line, box.Right, box.Bottom}, c.FG)
		}
		// 囲み（1: 下・2: 右・4: 上・8: 左）
		if c.Enclosure&1 != 0 {
			fillAlpha(dc, RECT{box.Left, box.Bottom - line, box.Right, box.Bottom}, c.FG)
		}
		if c.Enclosure&2 != 0 {
			fillAlpha(dc, RECT{box.Right - line, box.Top, box.Right, box.Bottom}, c.FG)
		}
		if c.Enclosure&4 != 0 {
			fillAlpha(dc, RECT{box.Left, box.Top, box.Right, box.Top + line}, c.FG)
		}
		if c.Enclosure&8 != 0 {
			fillAlpha(dc, RECT{box.Left, box.Top, box.Left + line, box.Bottom}, c.FG)
		}
	}
}

// videoRect は、プレビュー欄の中で映像が表示されている範囲（静止画が無ければ 16:9 で当てはめた範囲）。
func (a *App) videoRect() RECT {
	p := a.rcPreview
	pw, ph := float64(p.Right-p.Left), float64(p.Bottom-p.Top)
	w, h := 16.0, 9.0
	if a.thumb != nil && a.thumb.w > 0 {
		w, h = float64(a.thumb.w), float64(a.thumb.h)
	}
	sc := min(pw/w, ph/h)
	dw, dh := w*sc, h*sc
	l, t := float64(p.Left)+(pw-dw)/2, float64(p.Top)+(ph-dh)/2
	return RECT{int32(l), int32(t), int32(l + dw), int32(t + dh)}
}

// capFont は、高さ h・幅 w（ドット）の字幕の書体（OS の標準の日本語のゴシック体）。
func (a *App) capFont(h, w int) uintptr {
	k := [2]int{h, w}
	if f, ok := a.capFonts[k]; ok {
		return f
	}
	if len(a.capFonts) > 64 {
		for _, f := range a.capFonts {
			call(pDeleteObject, f)
		}
		a.capFonts = map[[2]int]uintptr{}
	}
	f := call(pCreateFontW, uintptr(-h), uintptr(w), 0, 0, 600, 0, 0, 0, 1, 0, 0, 5, 0, uintptr(unsafe.Pointer(w16("Yu Gothic"))))
	a.capFonts[k] = f
	return f
}

// drawCapText は、1 文字を枠 g の中央に描く。縁取りの色があれば、周りに縁取りを付ける。
func (a *App) drawCapText(dc uintptr, s string, g RECT, fg, stroke [4]uint8) {
	h := int(g.Bottom - g.Top)
	w := int(g.Right - g.Left)
	if h < 2 || w < 1 {
		return
	}
	// 中型など幅の狭い枠に全角の文字を置くときは、書体の平均の幅（全角の半分）を枠の半分にして横を詰める
	fw := 0
	if r := []rune(s); w*10 < h*8 && len(r) == 1 && r[0] >= 0x2E80 {
		fw = w / 2
	}
	call(pSelectObject, dc, a.capFont(h, fw))
	u := w16(s)
	flags := uintptr(dtCenter | dtVCenter | dtSingleLine | dtNoPrefix)
	if stroke[3] > 0 {
		call(pSetTextColor, dc, rgb(int(stroke[0]), int(stroke[1]), int(stroke[2])))
		d := max(1, int32(h/18))
		for _, o := range [][2]int32{{-d, 0}, {d, 0}, {0, -d}, {0, d}, {-d, -d}, {d, d}, {-d, d}, {d, -d}} {
			r := RECT{g.Left + o[0], g.Top + o[1], g.Right + o[0], g.Bottom + o[1]}
			call(pDrawTextW, dc, uintptr(unsafe.Pointer(u)), ^uintptr(0), uintptr(unsafe.Pointer(&r)), flags)
		}
	}
	call(pSetTextColor, dc, rgb(int(fg[0]), int(fg[1]), int(fg[2])))
	call(pDrawTextW, dc, uintptr(unsafe.Pointer(u)), ^uintptr(0), uintptr(unsafe.Pointer(&g)), flags)
}

// fillAlpha は、r を色 c（不透明度つき）で塗る。
func fillAlpha(dc uintptr, r RECT, c [4]uint8) {
	if c[3] == 255 {
		fillRect(dc, int(r.Left), int(r.Top), int(r.Right), int(r.Bottom), rgb(int(c[0]), int(c[1]), int(c[2])))
		return
	}
	blendRect(dc, r, rgb(int(c[0]), int(c[1]), int(c[2])), c[3])
}

// drawGlyph は、外字の絵を、文字の色で枠 g に描く。
func drawGlyph(dc uintptr, gl *core.DRCSGlyph, g RECT, fg [4]uint8) {
	if gl.W <= 0 || gl.H <= 0 {
		return
	}
	bi := BITMAPINFOHEADER{Size: 40, Width: int32(gl.W), Height: -int32(gl.H), Planes: 1, BitCount: 32}
	var bits unsafe.Pointer
	mdc := call(pCreateCompatibleDC, dc)
	bmp := call(pCreateDIBSection, mdc, uintptr(unsafe.Pointer(&bi)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if bmp == 0 {
		call(pDeleteDC, mdc)
		return
	}
	px := unsafe.Slice((*byte)(bits), gl.W*gl.H*4)
	for i, al := range gl.Alpha {
		al := uint32(al) * uint32(fg[3]) / 255
		// 乗算済みの BGRA
		px[i*4+0] = byte(uint32(fg[2]) * al / 255)
		px[i*4+1] = byte(uint32(fg[1]) * al / 255)
		px[i*4+2] = byte(uint32(fg[0]) * al / 255)
		px[i*4+3] = byte(al)
	}
	old := call(pSelectObject, mdc, bmp)
	blend := uintptr(1)<<24 | uintptr(255)<<16 // AC_SRC_ALPHA・不透明度 255
	call(pAlphaBlend, dc, uintptr(g.Left), uintptr(g.Top), uintptr(g.Right-g.Left), uintptr(g.Bottom-g.Top), mdc, 0, 0, uintptr(gl.W), uintptr(gl.H), blend)
	call(pSelectObject, mdc, old)
	call(pDeleteObject, bmp)
	call(pDeleteDC, mdc)
}

// blendRect は、r を色 color・不透明度 alpha（0〜255）で覆う。
func blendRect(dc uintptr, r RECT, color uintptr, alpha byte) {
	mdc := call(pCreateCompatibleDC, dc)
	bmp := call(pCreateCompatibleBmp, dc, 1, 1)
	old := call(pSelectObject, mdc, bmp)
	fillRect(mdc, 0, 0, 1, 1, color)
	blend := uintptr(alpha) << 16 // BLENDFUNCTION{AC_SRC_OVER, 0, alpha, 0}
	call(pAlphaBlend, dc, uintptr(r.Left), uintptr(r.Top), uintptr(r.Right-r.Left), uintptr(r.Bottom-r.Top), mdc, 0, 0, 1, 1, blend)
	call(pSelectObject, mdc, old)
	call(pDeleteObject, bmp)
	call(pDeleteDC, mdc)
}

// toggleCaptions は、プレビューへの字幕の表示を切り替え、次に起動したときのために保存する。
func (a *App) toggleCaptions() {
	a.showCaptions = !a.showCaptions
	s := loadSettings()
	s.HideCaptions = !a.showCaptions
	saveSettings(s)
	a.createMenu()
	a.invalidate()
}
