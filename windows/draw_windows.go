package main

// 描画: プレビュー・位置の表示・タイムライン・選択範囲。仕様: docs/spec/gui.md#タイムライン

import (
	"github.com/yuki-untitled/kittoku/core"
	"github.com/yuki-untitled/kittoku/i18n"
	"strings"
	"unsafe"
)

// ------------------------------------------------------------------
// 描画
// ------------------------------------------------------------------
func (a *App) paint() {
	var ps PAINTSTRUCT
	hdc := call(pBeginPaint, a.hwnd, uintptr(unsafe.Pointer(&ps)))
	var rc RECT
	call(pGetClientRect, a.hwnd, uintptr(unsafe.Pointer(&rc)))
	w, h := int(rc.Right), int(rc.Bottom)
	if w > 0 && h > 0 {
		mdc := call(pCreateCompatibleDC, hdc)
		bmp := call(pCreateCompatibleBmp, hdc, uintptr(w), uintptr(h))
		old := call(pSelectObject, mdc, bmp)
		a.draw(mdc, w, h)
		call(pBitBlt, hdc, 0, 0, uintptr(w), uintptr(h), mdc, 0, 0, srcCopy)
		call(pSelectObject, mdc, old)
		call(pDeleteObject, bmp)
		call(pDeleteDC, mdc)
	}
	call(pEndPaint, a.hwnd, uintptr(unsafe.Pointer(&ps)))
}

func (a *App) tlGeom() (x0, x1, y0, y1 int) {
	S := a.S
	return int(a.rcTL.Left) + S(8), int(a.rcTL.Right) - S(8), int(a.rcTL.Top) + S(14), int(a.rcTL.Bottom) - S(14)
}

func (a *App) tlX(t float64) int {
	x0, x1, _, _ := a.tlGeom()
	d := a.s.Info.Duration
	if d < 0.001 {
		d = 0.001
	}
	return x0 + int(t/d*float64(x1-x0))
}

func (a *App) draw(dc uintptr, w, h int) {
	S := a.S
	fillRect(dc, 0, 0, w, h, uintptr(call(pGetSysColor, colorBtnFace)))
	call(pSetBkMode, dc, 1)

	// プレビュー
	p := a.rcPreview
	fillRect(dc, int(p.Left), int(p.Top), int(p.Right), int(p.Bottom), rgb(17, 17, 17))
	if a.thumb != nil && a.thumb.w > 0 {
		drawImage(dc, a.thumb, p)
	} else {
		call(pSelectObject, dc, a.font)
		call(pSetTextColor, dc, rgb(170, 170, 170))
		msg := i18n.T("preview.drop")
		if a.s != nil {
			if a.ffmpeg == "" {
				msg = i18n.T("preview.no_ffmpeg")
			} else {
				msg = i18n.T("preview.loading")
			}
		}
		drawText(dc, msg, p, dtCenter|dtVCenter|dtSingleLine)
	}
	a.drawCaption(dc)
	a.drawStrip(dc)

	if a.s == nil || len(a.s.Bounds) == 0 {
		return
	}

	// 位置表示
	call(pSelectObject, dc, a.fontBig)
	call(pSetTextColor, dc, rgb(0, 0, 0))
	txt := a.s.PosText() // 仕様: docs/spec/gui.md#位置の移動すべてキーフレーム単位
	if a.play != nil {
		txt = core.FmtTime(a.playT) // 再生中は再生している時刻
	}
	drawText(dc, txt, a.rcPos, dtCenter|dtVCenter|dtSingleLine)

	// タイムライン
	x0, x1, y0, y1 := a.tlGeom()
	fillRect(dc, x0-1, y0-1, x1+1, y1+1, rgb(190, 190, 190))
	fillRect(dc, x0, y0, x1, y1, rgb(232, 232, 232))
	segColor := rgb(156, 199, 255)
	if a.s.Remove {
		segColor = rgb(255, 150, 150) // 消す区間は赤系。仕様: docs/spec/remove-mode.md#モード
	}
	for _, sg := range a.s.Segs {
		fillRect(dc, a.tlX(a.posT(sg[0])), y0, a.tlX(a.posT(sg[1]))+1, y1, segColor)
	}
	ia, ib := a.tlX(a.posT(a.s.In)), a.tlX(a.posT(a.s.Out))
	fillRect(dc, ia, y0, ib+1, y1, rgb(255, 210, 122))
	fillRect(dc, ia, y0, ia+S(2), y1, rgb(224, 154, 0))
	fillRect(dc, ib-S(1), y0, ib+S(1), y1, rgb(224, 154, 0))
	tick := call(pCreateSolidBrush, rgb(110, 110, 110))
	lastX := -1
	for i := 0; i < len(a.s.Bounds)-1; i++ {
		x := a.tlX(a.s.Bounds[i].T)
		if x == lastX {
			continue
		}
		lastX = x
		rc := RECT{int32(x), int32(y1 - S(7)), int32(x + 1), int32(y1)}
		call(pFillRect, dc, uintptr(unsafe.Pointer(&rc)), tick)
	}
	call(pDeleteObject, tick)
	px := a.tlX(a.displayT()) // 再生中は再生している時刻
	fillRect(dc, px-S(1), int(a.rcTL.Top)+S(2), px+S(1)+1, int(a.rcTL.Bottom)-S(2), rgb(208, 0, 0))
	fillRect(dc, px-S(5), int(a.rcTL.Top)+S(2), px+S(6), int(a.rcTL.Top)+S(8), rgb(208, 0, 0))

	// 選択範囲の表示（Mac 版と同じ文。控えめな灰色）。仕様: docs/spec/gui.md#範囲と区間
	call(pSelectObject, dc, a.font)
	call(pSetTextColor, dc, rgb(110, 110, 110))
	sel := a.s.SelText()
	drawText(dc, strings.ReplaceAll(sel, "    ", "\n"), a.rcSel, dtWordBreak|dtNoPrefix) // 区間の欄の幅で折り返す
}
