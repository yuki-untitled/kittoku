package main

// 書き出しと、残す区間 / 消す区間の切り替え。仕様: docs/spec/gui.md#書き出し

import (
	"github.com/yuki-untitled/kittoku/core"
	"github.com/yuki-untitled/kittoku/i18n"
	"github.com/yuki-untitled/kittoku/internal/editor"
	"os"
	"path/filepath"
	"strings"
)

// ------------------------------------------------------------------
// 書き出し
// ------------------------------------------------------------------
func (a *App) onExport() {
	if !a.need() || a.busy {
		return
	}
	idx := a.exportRanges() // 位置の番号の組（スマートカットならフレーム、そうでなければキーフレームの境界）
	if len(idx) == 0 {
		if a.s.Remove {
			msgBox(a.hwnd, i18n.T("msg.nothing_to_export"), mbIconWarn)
		} else {
			msgBox(a.hwnd, i18n.T("msg.nothing_to_export_hint"), mbIconWarn)
		}
		return
	}
	src := a.s.Info.Path
	of := outFormats[a.outFormatIndex()]
	ext := of.ext
	if ext == "" {
		ext = filepath.Ext(src)
		if ext == "" {
			ext = ".ts"
		}
	}
	base := strings.TrimSuffix(filepath.Base(src), filepath.Ext(src))
	join := sendMsg(a.btn[idRadioJoin], bmGetCheck, 0, 0) == 1
	initial := filepath.Join(filepath.Dir(src), base+"_cut"+ext)
	kind := "MPEG-TS"
	if isMP4(of.id) {
		kind = "MP4"
	}
	out := fileDialog(a.hwnd, true, i18n.T("dlg.save_dest"), kind+" (*"+ext+")|*"+ext+"|"+i18n.T("filter.all")+" (*.*)|*.*", initial, strings.TrimPrefix(ext, "."))
	if out == "" {
		return
	}
	// 書き出すファイル（区間ごとに別なら <名前>_001.<拡張子> …）。Mac 版と同じ決め方。仕様: docs/spec/gui.md#書き出し
	jobs := editor.PlanJobs(out, idx, join)
	var exist []string
	for _, j := range jobs {
		if _, err := os.Stat(j.Out); err == nil && j.Out != out { // 保存ダイアログで尋ね済みの名前は除く
			exist = append(exist, filepath.Base(j.Out))
		}
	}
	if len(exist) > 0 && msgBox(a.hwnd, i18n.T("msg.overwrite", strings.Join(exist, "\n")), mbYesNo|mbIconWarn) != idYes {
		return
	}
	for _, j := range jobs {
		if sameFile(j.Out, src) {
			msgBox(a.hwnd, i18n.T("msg.same_as_source"), mbIconError)
			return
		}
	}
	a.setBusy(true)
	a.cancel.Store(false)
	finish := func(outs []string, err error) {
		a.setBusy(false)
		a.setProgress(0)
		if err != nil {
			setText(a.lblStatus, i18n.T("status.failed"))
			if err != core.ErrCancel {
				msgBox(a.hwnd, i18n.T("msg.export_failed", err), mbIconError)
			}
			return
		}
		setText(a.lblStatus, i18n.T("status.done", strings.Join(outs, ", ")))
		msgBox(a.hwnd, i18n.T("msg.export_done", strings.Join(outs, "\n")), mbIconInfo)
	}
	// MP4: 入れ替え・変換。仕様: docs/spec/convert.md
	if isMP4(of.id) {
		a.setBusy(false)
		var cj []convJob
		for _, j := range jobs {
			cj = append(cj, convJob{j.Out, a.s.TimeRanges(j.Segs)})
		}
		a.exportMP4(cj, finish)
		return
	}
	// スマートカット: フレーム単位で書き出す。仕様: docs/spec/smart-cut.md#書き出しの結果
	if a.smartOn() {
		var sj []smartJob
		for _, j := range jobs {
			sj = append(sj, smartJob{j.Out, j.Segs})
		}
		a.smartExport(sj, of.psize, finish)
		return
	}
	info := a.s.Info
	pkts := make([][][2]int64, len(jobs))
	for n, j := range jobs {
		pkts[n] = a.s.PktRanges(j.Segs)
	}
	go func() {
		var outs []string
		var err error
		for n, j := range jobs {
			nn := n
			a.post(func() {
				setText(a.lblStatus, i18n.T("status.exporting", nn+1, len(jobs), filepath.Base(j.Out)))
			})
			last := -1
			_, err = core.Export(info, pkts[nn], j.Out, of.psize, func(p float64) {
				if v := int(p * 200); v != last {
					last = v
					a.post(func() { a.setProgress((float64(nn) + p) / float64(len(jobs))) })
				}
			}, a.cancel.Load)
			if err != nil {
				break
			}
			outs = append(outs, j.Out)
		}
		a.post(func() { finish(outs, err) })
	}()
}

// setMode は「残す区間」「消す区間」を切り替える。区間があれば、反転するか消すかを確かめる。
// 仕様: docs/spec/remove-mode.md#モードの切り替え
func (a *App) syncModeRadios() {
	k, r := uintptr(1), uintptr(0)
	if a.s != nil && a.s.Remove {
		k, r = 0, 1
	}
	sendMsg(a.btn[idModeKeep], bmSetCheck, k, 0)
	sendMsg(a.btn[idModeRemove], bmSetCheck, r, 0)
}

func (a *App) setMode(remove bool) {
	check := a.syncModeRadios
	if a.s == nil || remove == a.s.Remove || a.busy {
		check()
		return
	}
	how := editor.ModeClear
	if len(a.s.Segs) > 0 {
		switch msgBox(a.hwnd, i18n.T("msg.mode_switch"), mbYesNoCancel|mbIconWarn) {
		case idYes:
			how = editor.ModeInvert
		case idNo:
			how = editor.ModeClear
		default:
			check()
			return
		}
	}
	a.s.SetMode(remove, how)
	check()
	a.markDirty()
	// 書き出し方をモードの既定に選び直す（消す区間は結合、残す区間は別ファイル）
	j := uintptr(0)
	if remove {
		j = 1
	}
	sendMsg(a.btn[idRadioJoin], bmSetCheck, j, 0)
	sendMsg(a.btn[idRadioSep], bmSetCheck, 1-j, 0)
	a.refreshList()
}

func sameFile(a, b string) bool {
	x, e1 := os.Stat(a)
	y, e2 := os.Stat(b)
	return e1 == nil && e2 == nil && os.SameFile(x, y)
}
