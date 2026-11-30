package main

// 操作ボタンの行（Windows 版）: アイコンのボタンを中央にそろえ、中央に再生 / 停止を置く。マウスを乗せると名前とキーを出す。
// 仕様: docs/spec/gui.md#画面の並び
// 仕様: docs/spec/playback.md#再生と停止

import (
	"slices"
	"strings"
	"unsafe"

	"github.com/yuki-untitled/kittoku/i18n"
)

// iconButtons は、操作ボタンの行のボタン（左から）。0 は区切り（少し離す）。
var iconButtons = []int{idFirst, idBack10, idPrev, idPlay, idNext, idFwd10, idLast, 0, idSetIn, idSetOut, idAddSeg}

// iconGlyphs は、各ボタンの絵（Segoe MDL2 Assets の文字。"[" "]" は普通の書体）。
var iconGlyphs = map[int]string{
	idFirst: "", idBack10: "", idPrev: "", idPlay: "", idNext: "",
	idFwd10: "", idLast: "", idSetIn: "[", idSetOut: "]", idAddSeg: "",
}

// iconTips は、各ボタンの名前の鍵と、ショートカットキー。
var iconTips = map[int][2]string{
	idFirst: {"btn.first", "Home"}, idBack10: {"btn.back10", "Shift+←"}, idPrev: {"btn.prev", "←"},
	idNext: {"btn.next", "→"}, idFwd10: {"btn.fwd10", "Shift+→"}, idLast: {"btn.last", "End"},
	idSetIn: {"btn.set_in", "I"}, idSetOut: {"btn.set_out", "O"}, idAddSeg: {"btn.add_seg", "A"},
}

const (
	ttsAlwaysTip   = 0x01
	ttsNoPrefix    = 0x02
	ttfIDIsHwnd    = 0x01
	ttfSubclass    = 0x10
	ttmAddTool     = 0x0432
	ttmUpdateTip   = 0x0439
	ttmSetMaxWidth = 0x0418
)

type toolInfo struct {
	Size     uint32
	Flags    uint32
	Hwnd     uintptr
	ID       uintptr
	Rect     RECT
	Inst     uintptr
	Text     *uint16
	LParam   uintptr
	Reserved uintptr
}

func (a *App) createIconButtons() {
	for _, id := range iconButtons {
		if id != 0 {
			a.btn[id] = a.mk("BUTTON", iconGlyphs[id], bsPush|wsTabStop, id)
		}
	}
	a.applyIconFonts()
	a.tips = call(pCreateWindowExW, 0, uintptr(unsafe.Pointer(w16("tooltips_class32"))), 0, ttsAlwaysTip|ttsNoPrefix,
		0, 0, 0, 0, a.hwnd, 0, 0, 0)
	sendMsg(a.tips, ttmSetMaxWidth, 0, uintptr(a.S(400)))
	for _, id := range iconButtons {
		if id == 0 {
			continue
		}
		ti := toolInfo{Flags: ttfIDIsHwnd | ttfSubclass, Hwnd: a.hwnd, ID: a.btn[id], Text: w16("")}
		ti.Size = uint32(unsafe.Sizeof(ti))
		call(pSendMessageW, a.tips, ttmAddTool, 0, uintptr(unsafe.Pointer(&ti)))
	}
}

// applyIconFonts は、アイコンの書体を画面の拡大率に合わせて作り直し、ボタンに設定する（拡大率が変わったときにも呼ぶ）。
func (a *App) applyIconFonts() {
	for _, f := range []uintptr{a.iconFont, a.markFont} {
		if f != 0 {
			call(pDeleteObject, f)
		}
	}
	a.iconFont = call(pCreateFontW, uintptr(-a.S(16)), 0, 0, 0, 400, 0, 0, 0, 1, 0, 0, 5, 0, uintptr(unsafe.Pointer(w16("Segoe MDL2 Assets"))))
	a.markFont = call(pCreateFontW, uintptr(-a.S(18)), 0, 0, 0, 700, 0, 0, 0, 1, 0, 0, 5, 0, uintptr(unsafe.Pointer(w16("Segoe UI"))))
	for _, id := range iconButtons {
		if id == 0 || a.btn[id] == 0 {
			continue
		}
		f := a.iconFont
		if id == idSetIn || id == idSetOut {
			f = a.markFont
		}
		sendMsg(a.btn[id], wmSetFont, f, 1)
	}
}

// tipText は、ボタンの名前（「開始に設定 (I)」のようなキーの書き添えは除く）と、キー。
func tipText(key, shortcut string) string {
	name := i18n.T(key)
	if i := strings.Index(name, " ("); i >= 0 {
		name = name[:i]
	}
	return name + "（" + shortcut + "）"
}

// updateTips は、言語や再生の状態に合わせて、ボタンの説明を入れ直す。
func (a *App) updateTips() {
	if a.tips == 0 {
		return
	}
	for _, id := range iconButtons {
		if id == 0 {
			continue
		}
		var s string
		if id == idPlay {
			k := "btn.play"
			if a.play != nil {
				k = "btn.stop"
			}
			s = tipText(k, i18n.T("key.space"))
			if a.ffmpeg == "" {
				s += "\n" + i18n.T("preview.no_ffmpeg")
			}
		} else {
			s = tipText(iconTips[id][0], iconTips[id][1])
		}
		ti := toolInfo{Flags: ttfIDIsHwnd | ttfSubclass, Hwnd: a.hwnd, ID: a.btn[id], Text: w16(s)}
		ti.Size = uint32(unsafe.Sizeof(ti))
		call(pSendMessageW, a.tips, ttmUpdateTip, 0, uintptr(unsafe.Pointer(&ti)))
	}
}

// layoutControlRow は、操作ボタンの行を、幅 w の中央にそろえて y に並べる。
func (a *App) layoutControlRow(y, w int) {
	S := a.S
	bw, gap, sep := S(40), S(4), S(24)
	// 再生 / 停止ボタンを画面の真ん中に置き、その左のボタンは右から左へ、右のボタンは左から右へ並べる
	pw := S(56)
	px := (w - pw) / 2
	call(pMoveWindow, a.btn[idPlay], uintptr(px), uintptr(y), uintptr(pw), uintptr(S(32)), 1)
	mid := slices.Index(iconButtons, idPlay)
	x := px - gap
	for k := mid - 1; k >= 0; k-- {
		if id := iconButtons[k]; id == 0 {
			x -= sep
		} else {
			x -= bw
			call(pMoveWindow, a.btn[id], uintptr(x), uintptr(y+S(1)), uintptr(bw), uintptr(S(30)), 1)
			x -= gap
		}
	}
	x = px + pw + gap
	for _, id := range iconButtons[mid+1:] {
		if id == 0 {
			x += sep
			continue
		}
		call(pMoveWindow, a.btn[id], uintptr(x), uintptr(y+S(1)), uintptr(bw), uintptr(S(30)), 1)
		x += bw + gap
	}
}
