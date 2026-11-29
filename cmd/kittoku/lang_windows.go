package main

// 日英の切り替え（Windows 版）: 最初の言語の決め方、選択の保存、再起動なしの文言の入れ替え。
// 仕様: docs/spec/i18n.md

import (
	"encoding/json"
	"os"
	"path/filepath"
	"unsafe"

	"github.com/yuki-untitled/kittoku/i18n"
)

// langMenuTitle は言語メニューの見出し。読めない言語に切り替えても場所が分かるよう、両方を並べて固定する。
// 仕様: docs/spec/i18n.md#切り替え
const langMenuTitle = "言語 / Language"

// languages の名前は、どちらの言語で表示しているときも、その言語自身の表記にする。
var languages = []struct {
	code, name string
	id         int
}{
	{"ja", "日本語", idMenuLangJa},
	{"en", "English", idMenuLangEn},
}

// pushButtons は押しボタンと、その文言の鍵。
var pushButtons = []int{idFirst, idBack10, idPrev, idNext, idFwd10, idLast, idSetIn, idSetOut, idAddSeg, idPlayer,
	idDelSeg, idClrSeg, idExport, idCancel}

var buttonKeys = map[int]string{
	idOpen: "btn.open", idFirst: "btn.first", idBack10: "btn.back10", idPrev: "btn.prev", idNext: "btn.next",
	idFwd10: "btn.fwd10", idLast: "btn.last", idSetIn: "btn.set_in", idSetOut: "btn.set_out", idAddSeg: "btn.add_seg",
	idPlayer: "btn.player", idDelSeg: "btn.del_seg", idClrSeg: "btn.clear_segs", idExport: "btn.export",
	idCancel: "btn.cancel", idRadioSep: "radio.separate", idRadioJoin: "radio.join", idModeKeep: "radio.keep",
	idModeRemove: "radio.remove", idSmart: "smart.toggle",
}

type settings struct {
	Lang string `json:"lang,omitempty"`
	// HideThumbs: サムネイル一覧を隠す。仕様: docs/spec/preview.md#サムネイル一覧
	HideThumbs bool `json:"hide_thumbs,omitempty"`
	// HideCaptions: プレビューに字幕を重ねない。仕様: docs/spec/captions.md#プレビューに重ねる
	HideCaptions bool `json:"hide_captions,omitempty"`
}

// settingsPath は利用者ごとの設定ファイル（%APPDATA%\kittoku\settings.json）。
func settingsPath() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "kittoku", "settings.json")
}

func loadSettings() settings {
	var s settings
	if p := settingsPath(); p != "" {
		if d, err := os.ReadFile(p); err == nil {
			json.Unmarshal(d, &s)
		}
	}
	return s
}

func saveSettings(s settings) {
	p := settingsPath()
	if p == "" {
		return
	}
	if d, err := json.MarshalIndent(s, "", "  "); err == nil && os.MkdirAll(filepath.Dir(p), 0o755) == nil {
		os.WriteFile(p, append(d, '\n'), 0o644)
	}
}

// initLang は、保存した選択があればそれを、無ければ OS の表示言語（日本語なら日本語、それ以外は英語）を使う。
// 仕様: docs/spec/i18n.md#最初に表示する言語
func initLang() {
	if l := loadSettings().Lang; l != "" && i18n.SetLang(l) {
		return
	}
	i18n.SetLang(i18n.DetectOS())
}

// setLanguage は言語を切り替え、選択を保存し、再起動せずに画面の文言を入れ替える。
// 仕様: docs/spec/i18n.md#切り替え
func (a *App) setLanguage(code string) {
	if code == i18n.Lang() || !i18n.SetLang(code) {
		return
	}
	s := loadSettings()
	s.Lang = code
	saveSettings(s)
	a.applyTexts()
}

// applyTexts は、画面のすべての文言をいまの言語で設定し直す。区間や選択などの状態は変えない。
func (a *App) applyTexts() {
	for id, key := range buttonKeys {
		setText(a.btn[id], i18n.T(key))
	}
	setText(a.lblFmt, i18n.T("label.format"))
	sel := int(int32(sendMsg(a.cmbFmt, cbGetCurSel, 0, 0)))
	sendMsg(a.cmbFmt, cbResetContent, 0, 0)
	for _, it := range outFormats {
		call(pSendMessageW, a.cmbFmt, cbAddString, 0, uintptr(unsafe.Pointer(w16(i18n.T(it.label)))))
	}
	if sel < 0 {
		sel = 0
	}
	sendMsg(a.cmbFmt, cbSetCurSel, uintptr(sel), 0)
	if a.info == nil {
		setText(a.lblFile, i18n.T("label.no_file"))
		if !a.busy {
			setText(a.lblInfo, "")
		}
	} else {
		setText(a.lblInfo, a.infoText())
	}
	if !a.busy {
		setText(a.lblStatus, i18n.T("status.idle"))
	}
	a.applyConvertTexts()
	a.applyCaptionTexts()
	a.createMenu()
	a.refreshList()
	a.updateTitle()
	a.invalidate()
}
