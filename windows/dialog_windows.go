package main

// ファイルを開く・保存するダイアログ。

import (
	"github.com/yuki-untitled/kittoku/i18n"
	"syscall"
	"unicode/utf16"
	"unsafe"
)

// ------------------------------------------------------------------
// ダイアログ
// ------------------------------------------------------------------
func u16list(s string) []uint16 { // '|' 区切り → NUL区切り+二重NUL終端
	u := utf16.Encode([]rune(s))
	for i, c := range u {
		if c == '|' {
			u[i] = 0
		}
	}
	return append(u, 0, 0)
}

func fileDialog(owner uintptr, save bool, title, filter, initial, defExt string) string {
	buf := make([]uint16, 32768)
	if initial != "" {
		copy(buf, utf16.Encode([]rune(initial)))
	}
	flt := u16list(filter)
	ofn := OPENFILENAMEW{
		HwndOwner:    owner,
		LpstrFilter:  &flt[0],
		NFilterIndex: 1,
		LpstrFile:    &buf[0],
		NMaxFile:     uint32(len(buf)),
		LpstrTitle:   w16(title),
	}
	ofn.LStructSize = uint32(unsafe.Sizeof(ofn))
	if save {
		ofn.Flags = 0x2 | 0x800 | 0x80000 // OVERWRITEPROMPT|PATHMUSTEXIST|EXPLORER
		ofn.LpstrDefExt = w16(defExt)
		if call(pGetSaveFileNameW, uintptr(unsafe.Pointer(&ofn))) == 0 {
			return ""
		}
	} else {
		ofn.Flags = 0x1000 | 0x800 | 0x80000 | 0x4 // FILEMUSTEXIST|PATHMUSTEXIST|EXPLORER|HIDEREADONLY
		if call(pGetOpenFileNameW, uintptr(unsafe.Pointer(&ofn))) == 0 {
			return ""
		}
	}
	return syscall.UTF16ToString(buf)
}

func (a *App) onOpen() {
	if a.busy || !a.confirmDiscard() {
		return
	}
	p := fileDialog(a.hwnd, false, i18n.T("dlg.open_ts"), tsFilter(), "", "")
	if p != "" {
		a.openPath(p)
	}
}
