package main

// 操作（位置の移動・範囲と区間）と、録画の読み込み。仕様: docs/spec/gui.md#位置の移動すべてキーフレーム単位

import (
	"github.com/yuki-untitled/kittoku/core"
	"github.com/yuki-untitled/kittoku/i18n"
	"github.com/yuki-untitled/kittoku/internal/editor"
	"os"
	"path/filepath"
	"unsafe"
)

// ------------------------------------------------------------------
// 操作
// ------------------------------------------------------------------
func (a *App) goTo(i int) {
	if !a.need() {
		return
	}
	a.stopPlay(false) // 再生中なら止めてから動かす。仕様: docs/spec/playback.md#再生と停止
	old := a.stripPositions()
	a.s.GoTo(i) // 端で止まる
	a.stripMoved(old)
	a.syncCaptionSel()
	a.invalidate()
	call(pSetTimer, a.hwnd, 1, 180, 0) // サムネイル取得をデバウンス
}

func (a *App) step(d int) {
	if !a.need() {
		return
	}
	a.stopPlay(false) // 止めた位置を基準に動かす
	a.goTo(a.s.Cur + d)
}

func (a *App) setIn() {
	if a.need() {
		a.s.SetIn()
		a.invalidate()
	}
}

func (a *App) setOut() {
	if a.need() {
		a.s.SetOut()
		a.invalidate()
	}
}

func (a *App) tlMouse(x int) {
	if !a.need() {
		return
	}
	x0, x1, _, _ := a.tlGeom()
	t := float64(x-x0) / float64(x1-x0) * a.s.Info.Duration
	a.goTo(a.nearestPos(t))
}

func (a *App) refreshList() {
	sendMsg(a.list, lbResetContent, 0, 0)
	if a.s == nil {
		return
	}
	for n := range a.s.Segs {
		call(pSendMessageW, a.list, lbAddString, 0, uintptr(unsafe.Pointer(w16(a.s.SegText(n)))))
	}
	a.invalidate()
}

func (a *App) addSeg() {
	if !a.need() {
		return
	}
	if a.s.AddSeg() != nil {
		msgBox(a.hwnd, i18n.T("msg.end_before_start"), mbIconWarn)
		return
	}
	a.markDirty()
	a.refreshList()
}

func (a *App) delSeg() {
	i := int(int32(sendMsg(a.list, lbGetCurSel, 0, 0)))
	if a.s != nil && i >= 0 && i < len(a.s.Segs) {
		a.s.DelSeg(i)
		a.markDirty()
		a.refreshList()
	}
}

func (a *App) setBusy(b bool) {
	a.busy = b
	if b {
		a.stopPlay(false)
	}
	defer a.updatePlayButton()
	en := func(id int, v bool) {
		x := uintptr(0)
		if v {
			x = 1
		}
		call(pEnableWindow, a.btn[id], x)
	}
	en(idExport, !b)
	en(idOpen, !b)
	en(idCancel, b)
	if a.btn[idSmart] != 0 {
		a.updateSmartButton()
	}
}

func (a *App) setProgress(p float64) {
	pos := int(p * 1000)
	if pos != a.lastPBPos {
		a.lastPBPos = pos
		sendMsg(a.pbar, pbmSetPos, uintptr(pos), 0)
	}
}

// ------------------------------------------------------------------
// ファイル読み込み
// ------------------------------------------------------------------
func (a *App) openPath(path string) { a.openSource(path, nil) }

// infoText は、開いている録画の形式・長さなどの 1 行の説明を、いまの言語で返す。
func (a *App) infoText() string {
	var size int64
	if st, e := os.Stat(a.s.Info.Path); e == nil {
		size = st.Size()
	}
	return a.s.InfoText(size)
}

// openSource は録画を開く。開き終わったら after を呼ぶ（プロジェクトの区間と設定を戻すため）。
func (a *App) openSource(path string, after func()) {
	if a.busy {
		return
	}
	a.stopPlay(false)
	a.projPath, a.dirty = "", false
	a.setBusy(true)
	a.cancel.Store(false)
	a.s, a.thumb = nil, nil // 前の録画の区間・プレビューは消す
	a.stripImgs = map[stripKey]*thumbImg{}
	a.refreshList()
	a.refreshCaptionList()
	setText(a.lblFile, filepath.Base(path))
	setText(a.lblInfo, i18n.T("info.scanning"))
	a.invalidate()
	go func() {
		last := -1
		info, err := core.Scan(path, func(p float64) {
			if v := int(p * 200); v != last {
				last = v
				a.post(func() { a.setProgress(p) })
			}
		}, a.cancel.Load)
		a.post(func() {
			a.setBusy(false)
			a.setProgress(0)
			if err != nil {
				setText(a.lblInfo, "")
				if err != core.ErrCancel {
					msgBox(a.hwnd, err.Error(), mbIconError)
				}
				return
			}
			a.s = editor.New(info) // 先頭にいて、全体を選んだ状態
			setText(a.lblFile, filepath.Base(path))
			setText(a.lblInfo, a.infoText())
			a.updateTitle()
			a.updateSmartButton()
			a.updatePlayButton() // 開き終わってから、再生ボタンを押せるようにする（setBusy(false) の時点では、まだ開いていない）
			if r := a.smartReason(); r != "" {
				setText(a.lblStatus, r) // スマートカットを使えない理由。仕様: docs/spec/smart-cut.md#対応する映像
			}
			a.loadCaptions()
			if after != nil {
				after()
			}
			a.goTo(0)
		})
	}()
}
