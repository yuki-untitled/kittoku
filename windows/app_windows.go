package main

// アプリの状態と、画面の部品・書体・並べ方。仕様: docs/spec/gui.md#画面の並び

import (
	"github.com/yuki-untitled/kittoku/internal/editor"
	"sync/atomic"
	"time"
	"unsafe"
)

const appName = "kittoku"

// ------------------------------------------------------------------
// アプリ状態
// ------------------------------------------------------------------
type thumbImg struct {
	w, h int
	bgr  []byte // top-down, 24bit, 行4バイト整列
}

type App struct {
	hwnd    uintptr
	dpi     int
	font    uintptr
	fontBig uintptr
	// fontHead: ファイル名と、区間・字幕の欄の見出し（Mac 版の headline と同じ太字）
	fontHead uintptr
	// 中段の左右の欄の見出し（「区間」「字幕」）。仕様: docs/spec/gui.md#画面の並び
	lblSegs, lblCaps uintptr

	btn                               map[int]uintptr
	lblFile, lblInfo, lblStatus, pbar uintptr
	list                              uintptr
	lblFmt, cmbFmt                    uintptr
	// MP4 に変換するときの、かんたん設定の行
	lblConv, cmbCodec, cmbQuality, cmbRes, lblCodecNote uintptr
	rcPreview, rcPos, rcTL, rcSel                       RECT
	// サムネイル一覧。仕様: docs/spec/preview.md#サムネイル一覧
	rcStrip    RECT
	showThumbs bool
	stripImgs  map[stripKey]*thumbImg
	stripSeq   int
	// 字幕。仕様: docs/spec/captions.md
	edSearch, capList uintptr
	capTab            bool  // 区間リストの欄に字幕の一覧を出している
	capRows           []int // 一覧の各行の字幕の番号
	capShown          int   // 一覧で強調している字幕の番号（再生中に変わったら合わせ直す）
	showCaptions      bool
	// 再生。仕様: docs/spec/playback.md
	play       *player
	playT      float64
	playStripC int // 再生中の、サムネイル一覧の中心の位置
	wheelAcc   int // ためたホイールの量（120 で 1 つ動く）
	// サムネイル一覧を滑らかに流すための、ずらす量（枠の数）。仕様: docs/spec/preview.md#サムネイル一覧
	stripShift, stripAnimFrom, scrollPartial float64
	stripAnimAt, lastWheel                   time.Time
	swipeStepping                            bool
	lastHWheel                               time.Time // 最後に横のスクロールが届いた時刻
	iconFont, markFont                       uintptr
	tips                                     uintptr
	capFonts                                 map[[2]int]uintptr // 字幕の書体（高さ・幅ごと）

	// s: 開いている録画の編集の状態（現在位置・選択範囲・区間・モード・スマートカット・字幕）。開いていなければ nil。
	// Mac 版と同じ internal/editor を使い、操作の振る舞いを両方でそろえる。仕様: docs/spec/gui.md
	s *editor.Session
	// projPath: 開いている / 保存したプロジェクト。dirty: 未保存の変更がある。仕様: docs/spec/project-file.md
	projPath string
	dirty    bool

	busy   bool
	cancel atomic.Bool

	ffmpeg    string
	thumb     *thumbImg
	thumbSeq  int
	dragging  bool
	ready     bool
	q         chan func()
	lastPBPos int
}

var A = &App{q: make(chan func(), 1024), btn: map[int]uintptr{}, stripImgs: map[stripKey]*thumbImg{}, capFonts: map[[2]int]uintptr{}}

func (a *App) S(v int) int { return v * a.dpi / 96 }

func (a *App) post(f func()) {
	a.q <- f
	call(pPostMessageW, a.hwnd, wmApp, 0, 0)
}

func (a *App) mk(class, text string, style uint32, id int) uintptr {
	h := call(pCreateWindowExW, 0,
		uintptr(unsafe.Pointer(w16(class))), uintptr(unsafe.Pointer(w16(text))),
		uintptr(style|wsChild|wsVisible), 0, 0, 10, 10, a.hwnd, uintptr(id), 0, 0)
	if a.font != 0 {
		sendMsg(h, wmSetFont, a.font, 1)
	}
	return h
}

func (a *App) makeFonts() {
	if a.font != 0 {
		call(pDeleteObject, a.font)
		call(pDeleteObject, a.fontBig)
		call(pDeleteObject, a.fontHead)
	}
	mk := func(pt int, weight int) uintptr {
		return call(pCreateFontW, uintptr(-(pt * a.dpi / 72)), 0, 0, 0, uintptr(weight), 0, 0, 0,
			1, 0, 0, 5, 0, uintptr(unsafe.Pointer(w16("Yu Gothic UI"))))
	}
	a.font = mk(9, 400)
	a.fontBig = mk(13, 700)
	a.fontHead = mk(10, 700)
	if a.ready {
		for _, h := range a.allControls() {
			sendMsg(h, wmSetFont, a.font, 1)
		}
		a.applyHeadFonts()
		a.applyIconFonts()
	}
}

// applyHeadFonts は、ファイル名と、左右の欄の見出しを太字にする（Mac 版と同じ見た目）。
func (a *App) applyHeadFonts() {
	for _, h := range []uintptr{a.lblFile, a.lblSegs, a.lblCaps} {
		sendMsg(h, wmSetFont, a.fontHead, 1)
	}
}

func (a *App) allControls() []uintptr {
	hs := []uintptr{a.lblFile, a.lblInfo, a.lblStatus, a.list, a.lblFmt, a.cmbFmt, a.edSearch, a.capList}
	for _, h := range a.btn {
		hs = append(hs, h)
	}
	return hs
}

func (a *App) createControls() {
	a.btn[idOpen] = a.mk("BUTTON", "", bsPush|wsTabStop, idOpen)
	a.lblFile = a.mk("STATIC", "", ssLeft|ssNoPrefix|ssEndEllipsis, 0)
	a.lblInfo = a.mk("STATIC", "", ssLeft|ssNoPrefix|ssEndEllipsis, 0)
	for _, id := range pushButtons {
		a.btn[id] = a.mk("BUTTON", "", bsPush|wsTabStop, id)
	}
	a.createIconButtons()
	a.list = a.mk("LISTBOX", "", wsBorder|wsVScroll|lbsNoIntHeight, idList)
	a.btn[idRadioSep] = a.mk("BUTTON", "", bsAutoRadio|wsGroup|wsTabStop, idRadioSep)
	a.btn[idRadioJoin] = a.mk("BUTTON", "", bsAutoRadio, idRadioJoin)
	sendMsg(a.btn[idRadioSep], bmSetCheck, 1, 0)
	// 仕様: docs/spec/remove-mode.md#モード
	a.btn[idSmart] = a.mk("BUTTON", "", bsAutoCheckbox|wsGroup|wsTabStop, idSmart)
	// 「残す区間 / 消す区間」は、Mac 版の切り替えボタン（segmented）と同じく、押し込み式の 2 つのボタンにする
	a.btn[idModeKeep] = a.mk("BUTTON", "", bsAutoRadio|bsPushLike|wsGroup|wsTabStop, idModeKeep)
	a.btn[idModeRemove] = a.mk("BUTTON", "", bsAutoRadio|bsPushLike, idModeRemove)
	a.lblSegs = a.mk("STATIC", "", ssLeft|ssNoPrefix, 0)
	a.lblCaps = a.mk("STATIC", "", ssLeft|ssNoPrefix, 0)
	sendMsg(a.btn[idModeKeep], bmSetCheck, 1, 0)
	a.lblFmt = a.mk("STATIC", "", ssLeft|ssNoPrefix, 0)
	a.cmbFmt = a.mk("COMBOBOX", "", cbsDropList|wsVScroll|wsTabStop, idFormat)
	a.createConvertControls()
	a.createCaptionControls()
	a.pbar = a.mk("msctls_progress32", "", 0, idProgress)
	sendMsg(a.pbar, pbmSetRange32, 0, 1000)
	a.lblStatus = a.mk("STATIC", "", ssLeft|ssNoPrefix|ssEndEllipsis, 0)
	call(pEnableWindow, a.btn[idCancel], 0)
	a.applyHeadFonts()
}

func (a *App) layout(w, h int) {
	if !a.ready {
		return
	}
	S := a.S
	m := S(10)
	mv := func(hd uintptr, x, y, ww, hh int) {
		call(pMoveWindow, hd, uintptr(x), uintptr(y), uintptr(ww), uintptr(hh), 1)
	}
	mv(a.btn[idOpen], m, S(8), S(130), S(30))
	mv(a.lblFile, m+S(140), S(14), w-2*m-S(140), S(22))
	mv(a.lblInfo, m, S(42), w-2*m, S(20))

	y := h - S(8)
	y -= S(20)
	mv(a.lblStatus, m, y, w-2*m, S(20))
	y -= S(18)
	mv(a.pbar, m, y, w-2*m, S(14))
	y -= S(34)
	mv(a.btn[idExport], w-m-S(110), y, S(110), S(30))
	mv(a.btn[idCancel], w-m-S(110)-S(80), y, S(70), S(30))
	mv(a.btn[idRadioSep], m, y+S(4), S(170), S(24))
	mv(a.btn[idRadioJoin], m+S(180), y+S(4), S(150), S(24))
	mv(a.lblFmt, m+S(350), y+S(8), S(70), S(22))
	mv(a.cmbFmt, m+S(424), y+S(3), S(300), S(240))
	y -= S(34)
	a.layoutConvert(m, y+S(2), w)
	// 操作ボタンの行（アイコン。中央にそろえる）。仕様: docs/spec/gui.md#画面の並び
	y -= S(40)
	a.layoutControlRow(y, w)
	y -= S(60)
	a.rcTL = RECT{int32(m), int32(y), int32(w - m), int32(y + S(56))}
	y -= S(34)
	a.rcPos = RECT{int32(m), int32(y), int32(w - m - S(150)), int32(y + S(32))}
	mv(a.btn[idSmart], w-m-S(140), y+S(5), S(140), S(24))
	a.rcStrip = RECT{}
	if a.showThumbs {
		y -= S(4) + S(84)
		a.rcStrip = RECT{int32(m), int32(y), int32(w - m), int32(y + S(84))}
	}
	// 中段: 左に区間の欄、中央に動画、右に字幕の欄
	top, bottom := S(68), y-S(6)
	if bottom < top+S(160) {
		bottom = top + S(160)
	}
	lw, rw := S(250), S(270)
	// 区間の欄: 見出し、残す / 消す、選択範囲の表示、区間リスト、選択を削除・全クリア
	mv(a.lblSegs, m, top, lw, S(20))
	mv(a.btn[idModeKeep], m, top+S(24), lw/2, S(24))
	mv(a.btn[idModeRemove], m+lw/2, top+S(24), lw-lw/2, S(24))
	a.rcSel = RECT{int32(m), int32(top + S(54)), int32(m + lw), int32(top + S(54) + S(60))}
	listTop := top + S(118)
	mv(a.list, m, listTop, lw, bottom-listTop-S(36))
	mv(a.btn[idDelSeg], m, bottom-S(30), lw/2-S(2), S(30))
	mv(a.btn[idClrSeg], m+lw/2+S(2), bottom-S(30), lw/2-S(2), S(30))
	// 字幕の欄: 検索欄と一覧。仕様: docs/spec/captions.md#字幕の一覧から移動
	mv(a.lblCaps, w-m-rw, top, rw, S(20))
	mv(a.edSearch, w-m-rw, top+S(24), rw, S(24))
	mv(a.capList, w-m-rw, top+S(54), rw, bottom-top-S(54))
	a.rcPreview = RECT{int32(m + lw + S(8)), int32(top), int32(w - m - rw - S(8)), int32(bottom)}
	a.invalidate()
}

func (a *App) invalidate() { call(pInvalidateRect, a.hwnd, 0, 0) }

// relayout は、いまのウィンドウの大きさで並べ直す。
func (a *App) relayout() {
	var rc RECT
	call(pGetClientRect, a.hwnd, uintptr(unsafe.Pointer(&rc)))
	a.layout(int(rc.Right), int(rc.Bottom))
}
