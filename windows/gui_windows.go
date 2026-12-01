//go:build windows

// Windows 版 GUI。
// 仕様: docs/spec/gui.md
package main

import (
	"context"
	"fmt"
	"github.com/yuki-untitled/kittoku/core"
	"github.com/yuki-untitled/kittoku/i18n"
	"github.com/yuki-untitled/kittoku/internal/cli"
	"github.com/yuki-untitled/kittoku/internal/editor"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"
)

const appName = "kittoku"

// ------------------------------------------------------------------
// Win32 バインディング(標準ライブラリ syscall のみ使用)
// ------------------------------------------------------------------
var (
	user32   = syscall.NewLazyDLL("user32.dll")
	gdi32    = syscall.NewLazyDLL("gdi32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	comctl32 = syscall.NewLazyDLL("comctl32.dll")
	comdlg32 = syscall.NewLazyDLL("comdlg32.dll")
	shell32  = syscall.NewLazyDLL("shell32.dll")

	pRegisterClassExW      = user32.NewProc("RegisterClassExW")
	pCreateWindowExW       = user32.NewProc("CreateWindowExW")
	pDefWindowProcW        = user32.NewProc("DefWindowProcW")
	pGetMessageW           = user32.NewProc("GetMessageW")
	pGetFocus              = user32.NewProc("GetFocus")
	pIsChild               = user32.NewProc("IsChild")
	pTranslateMessage      = user32.NewProc("TranslateMessage")
	pDispatchMessageW      = user32.NewProc("DispatchMessageW")
	pPostQuitMessage       = user32.NewProc("PostQuitMessage")
	pPostMessageW          = user32.NewProc("PostMessageW")
	pSendMessageW          = user32.NewProc("SendMessageW")
	pMoveWindow            = user32.NewProc("MoveWindow")
	pSetWindowTextW        = user32.NewProc("SetWindowTextW")
	pGetClientRect         = user32.NewProc("GetClientRect")
	pBeginPaint            = user32.NewProc("BeginPaint")
	pEndPaint              = user32.NewProc("EndPaint")
	pInvalidateRect        = user32.NewProc("InvalidateRect")
	pFillRect              = user32.NewProc("FillRect")
	pDrawTextW             = user32.NewProc("DrawTextW")
	pSetTimer              = user32.NewProc("SetTimer")
	pKillTimer             = user32.NewProc("KillTimer")
	pSetCapture            = user32.NewProc("SetCapture")
	pReleaseCapture        = user32.NewProc("ReleaseCapture")
	pSetFocus              = user32.NewProc("SetFocus")
	pMessageBoxW           = user32.NewProc("MessageBoxW")
	pLoadCursorW           = user32.NewProc("LoadCursorW")
	pLoadImageW            = user32.NewProc("LoadImageW")
	pGetSystemMetrics      = user32.NewProc("GetSystemMetrics")
	pShowWindow            = user32.NewProc("ShowWindow")
	pUpdateWindow          = user32.NewProc("UpdateWindow")
	pGetKeyState           = user32.NewProc("GetKeyState")
	pEnableWindow          = user32.NewProc("EnableWindow")
	pGetDC                 = user32.NewProc("GetDC")
	pReleaseDC             = user32.NewProc("ReleaseDC")
	pGetSysColor           = user32.NewProc("GetSysColor")
	pGetSysColorBrush      = user32.NewProc("GetSysColorBrush")
	pSetWindowPos          = user32.NewProc("SetWindowPos")
	pDestroyWindow         = user32.NewProc("DestroyWindow")
	pSetProcessDPIAware    = user32.NewProc("SetProcessDPIAware")
	pCreateCompatibleDC    = gdi32.NewProc("CreateCompatibleDC")
	pCreateCompatibleBmp   = gdi32.NewProc("CreateCompatibleBitmap")
	pSelectObject          = gdi32.NewProc("SelectObject")
	pSaveDC                = gdi32.NewProc("SaveDC")
	pRestoreDC             = gdi32.NewProc("RestoreDC")
	pIntersectClipRect     = gdi32.NewProc("IntersectClipRect")
	pScreenToClient        = user32.NewProc("ScreenToClient")
	pDeleteObject          = gdi32.NewProc("DeleteObject")
	pDeleteDC              = gdi32.NewProc("DeleteDC")
	pBitBlt                = gdi32.NewProc("BitBlt")
	pCreateSolidBrush      = gdi32.NewProc("CreateSolidBrush")
	pSetBkMode             = gdi32.NewProc("SetBkMode")
	pSetTextColor          = gdi32.NewProc("SetTextColor")
	pCreateFontW           = gdi32.NewProc("CreateFontW")
	pGetDeviceCaps         = gdi32.NewProc("GetDeviceCaps")
	pStretchDIBits         = gdi32.NewProc("StretchDIBits")
	pSetStretchBltMode     = gdi32.NewProc("SetStretchBltMode")
	pGetModuleHandleW      = kernel32.NewProc("GetModuleHandleW")
	pGetConsoleProcessList = kernel32.NewProc("GetConsoleProcessList")
	pFreeConsole           = kernel32.NewProc("FreeConsole")
	pInitCommonControls    = comctl32.NewProc("InitCommonControlsEx")
	pGetOpenFileNameW      = comdlg32.NewProc("GetOpenFileNameW")
	pGetSaveFileNameW      = comdlg32.NewProc("GetSaveFileNameW")
	pDragQueryFileW        = shell32.NewProc("DragQueryFileW")
	pDragFinish            = shell32.NewProc("DragFinish")
	pShellExecuteW         = shell32.NewProc("ShellExecuteW")
)

// uintptrescapes により、引数中の unsafe.Pointer→uintptr 変換先がGCで解放/移動されない。
//
//go:uintptrescapes
func call(p *syscall.LazyProc, a ...uintptr) uintptr {
	r, _, _ := p.Call(a...)
	return r
}

type RECT struct{ Left, Top, Right, Bottom int32 }
type POINT struct{ X, Y int32 }
type MSG struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      POINT
}
type PAINTSTRUCT struct {
	Hdc         uintptr
	FErase      int32
	RcPaint     RECT
	FRestore    int32
	FIncUpdate  int32
	RgbReserved [32]byte
}
type WNDCLASSEXW struct {
	CbSize        uint32
	Style         uint32
	LpfnWndProc   uintptr
	CbClsExtra    int32
	CbWndExtra    int32
	HInstance     uintptr
	HIcon         uintptr
	HCursor       uintptr
	HbrBackground uintptr
	LpszMenuName  *uint16
	LpszClassName *uint16
	HIconSm       uintptr
}
type INITCOMMONCONTROLSEX struct{ Size, ICC uint32 }
type BITMAPINFOHEADER struct {
	Size          uint32
	Width, Height int32
	Planes        uint16
	BitCount      uint16
	Compression   uint32
	SizeImage     uint32
	XPels, YPels  int32
	ClrUsed       uint32
	ClrImportant  uint32
}
type OPENFILENAMEW struct {
	LStructSize       uint32
	HwndOwner         uintptr
	HInstance         uintptr
	LpstrFilter       *uint16
	LpstrCustomFilter *uint16
	NMaxCustFilter    uint32
	NFilterIndex      uint32
	LpstrFile         *uint16
	NMaxFile          uint32
	LpstrFileTitle    *uint16
	NMaxFileTitle     uint32
	LpstrInitialDir   *uint16
	LpstrTitle        *uint16
	Flags             uint32
	NFileOffset       uint16
	NFileExtension    uint16
	LpstrDefExt       *uint16
	LCustData         uintptr
	LpfnHook          uintptr
	LpTemplateName    *uint16
	PvReserved        uintptr
	DwReserved        uint32
	FlagsEx           uint32
}

const (
	wmSize           = 0x0005
	wmClose          = 0x0010
	wmDestroy        = 0x0002
	wmPaint          = 0x000F
	wmEraseBkgnd     = 0x0014
	wmGetMinMax      = 0x0024
	wmSetFont        = 0x0030
	wmCtlColorStatic = 0x0138
	wmKeyDown        = 0x0100
	wmCommand        = 0x0111
	wmTimer          = 0x0113
	wmMouseMove      = 0x0200
	wmLButtonDown    = 0x0201
	wmLButtonUp      = 0x0202
	wmMouseWheel     = 0x020A
	wmMouseHWheel    = 0x020E
	wmDropFiles      = 0x0233
	wmDpiChanged     = 0x02E0
	wmApp            = 0x8000
	wsOverlapped     = 0x00CF0000
	wsClipChild      = 0x02000000
	wsClipSibling    = 0x04000000
	wsVisible        = 0x10000000
	wsChild          = 0x40000000
	wsTabStop        = 0x00010000
	wsGroup          = 0x00020000
	wsBorder         = 0x00800000
	wsVScroll        = 0x00200000
	wsExAcceptFile   = 0x00000010
	bsPush           = 0x0
	bsAutoRadio      = 0x9
	bsPushLike       = 0x1000
	ssLeft           = 0x0
	ssNoPrefix       = 0x80
	ssEndEllipsis    = 0x4000
	lbsNoIntHeight   = 0x0100
	bmGetCheck       = 0x00F0
	bmSetCheck       = 0x00F1
	lbAddString      = 0x0180
	lbDeleteString   = 0x0182
	lbResetContent   = 0x0184
	lbGetCurSel      = 0x0188
	lbSetCurSel      = 0x0186
	cbAddString      = 0x0143
	cbGetCurSel      = 0x0147
	cbSetCurSel      = 0x014E
	cbResetContent   = 0x014B
	cbsDropList      = 0x0003
	pbmSetRange32    = 0x0406
	pbmSetPos        = 0x0402
	srcCopy          = 0x00CC0020
	idcArrow         = 32512
	swShowNormal     = 1
	dtCenter         = 0x1
	dtVCenter        = 0x4
	dtSingleLine     = 0x20
	dtEndEllipsis    = 0x8000
	dtWordBreak      = 0x0010
	dtNoPrefix       = 0x800
	colorBtnFace     = 15
	mbOK             = 0x0
	mbYesNo          = 0x4
	mbYesNoCancel    = 0x3
	mbIconError      = 0x10
	mbIconInfo       = 0x40
	mbIconWarn       = 0x30
	idYes            = 6
	idNo             = 7
	cwUseDefault     = 0x80000000

	idOpen = 101 + iota
	idFirst
	idBack10
	idPrev
	idNext
	idFwd10
	idLast
	idSetIn
	idSetOut
	idAddSeg
	idPlayer
	idDelSeg
	idClrSeg
	idRadioSep
	idRadioJoin
	idExport
	idCancel
	idList
	idProgress
	idFormat
	idModeKeep
	idModeRemove
	idMenuOpenProj
	idMenuSave
	idMenuSaveAs
	idMenuExit
	idMenuLangJa
	idMenuLangEn
	idMenuThumbs
	idMenuCaptions
	idSmart
	idCodec
	idQuality
	idRes
	idCapSearch
	idCapList
	idPlay
	idMenuPlayer
	idMenuExport
	idMenuFindCaption
)

// 出力形式。psize: 0=元と同じ / 188=TS / 192=M2TS系(BDAV, AVCHD)
// id はプロジェクトファイルと CLI で使う名前（docs/spec/cli.md の --format）。
var outFormats = []struct {
	label string // 文言の鍵（i18n）
	psize int
	ext   string // "" = 元の拡張子のまま
	id    string
}{
	{"fmt.same", 0, "", "same"},
	{"fmt.ts", 188, ".ts", "ts"},
	{"fmt.m2ts", 192, ".m2ts", "m2ts"},
	{"fmt.mts", 192, ".mts", "mts"},
	{"fmt.mp4_remux", 0, ".mp4", "mp4-remux"}, // 仕様: docs/spec/convert.md#使い方
	{"fmt.mp4", 0, ".mp4", "mp4"},
}

func tsFilter() string {
	return "MPEG-TS / AVCHD (*.ts;*.mts;*.m2ts;*.m2t;*.trp;*.tp)|*.ts;*.mts;*.m2ts;*.m2t;*.trp;*.tp|" + i18n.T("filter.all") + " (*.*)|*.*"
}

// 文字列UTF-16化(呼び出し中にGCされないよう直近256件を保持)
var (
	strKeep [256]*uint16
	strIdx  int
)

func w16(s string) *uint16 {
	p, err := syscall.UTF16PtrFromString(strings.ReplaceAll(s, "\x00", ""))
	if err != nil {
		p, _ = syscall.UTF16PtrFromString("?")
	}
	strKeep[strIdx%len(strKeep)] = p
	strIdx++
	return p
}

func rgb(r, g, b int) uintptr { return uintptr(r | g<<8 | b<<16) }

func sendMsg(h uintptr, m uint32, w, l uintptr) uintptr {
	return call(pSendMessageW, h, uintptr(m), w, l)
}

func setText(h uintptr, s string) { call(pSetWindowTextW, h, uintptr(unsafe.Pointer(w16(s)))) }

func msgBox(owner uintptr, text string, flags uintptr) int {
	return int(call(pMessageBoxW, owner, uintptr(unsafe.Pointer(w16(text))), uintptr(unsafe.Pointer(w16(appName))), flags))
}

func fillRect(dc uintptr, l, t, r, b int, color uintptr) {
	br := call(pCreateSolidBrush, color)
	rc := RECT{int32(l), int32(t), int32(r), int32(b)}
	call(pFillRect, dc, uintptr(unsafe.Pointer(&rc)), br)
	call(pDeleteObject, br)
}

func drawText(dc uintptr, s string, rc RECT, flags uintptr) {
	u := utf16.Encode([]rune(s))
	u = append(u, 0)
	call(pDrawTextW, dc, uintptr(unsafe.Pointer(&u[0])), ^uintptr(0), uintptr(unsafe.Pointer(&rc)), flags)
}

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

// ------------------------------------------------------------------
// サムネイル(ffmpegがあれば)
// ------------------------------------------------------------------
func findExe(names []string, extra []string) string {
	exe, _ := os.Executable()
	dirs := append([]string{filepath.Dir(exe)}, extra...)
	for _, n := range names {
		for _, d := range dirs {
			p := filepath.Join(d, n+".exe")
			if st, err := os.Stat(p); err == nil && !st.IsDir() {
				return p
			}
		}
		if p, err := exec.LookPath(n); err == nil {
			return p
		}
	}
	return ""
}

func hiddenCmd(ctx context.Context, name string, args ...string) *exec.Cmd {
	var c *exec.Cmd
	if ctx != nil {
		c = exec.CommandContext(ctx, name, args...)
	} else {
		c = exec.Command(name, args...)
	}
	c.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x08000000} // CREATE_NO_WINDOW
	return c
}

func decodePPM(d []byte) *thumbImg {
	if len(d) < 11 || d[0] != 'P' || d[1] != '6' {
		return nil
	}
	pos := 2
	readInt := func() int {
		for pos < len(d) && (d[pos] == ' ' || d[pos] == '\n' || d[pos] == '\r' || d[pos] == '\t') {
			pos++
		}
		v := 0
		for pos < len(d) && d[pos] >= '0' && d[pos] <= '9' {
			v = v*10 + int(d[pos]-'0')
			pos++
		}
		return v
	}
	w, h, mx := readInt(), readInt(), readInt()
	pos++ // 1文字の空白
	if w <= 0 || h <= 0 || mx != 255 || pos+w*h*3 > len(d) {
		return nil
	}
	stride := (w*3 + 3) &^ 3
	out := make([]byte, stride*h)
	for y := 0; y < h; y++ {
		src := d[pos+y*w*3 : pos+(y+1)*w*3]
		dst := out[y*stride:]
		for x := 0; x < w; x++ {
			dst[x*3], dst[x*3+1], dst[x*3+2] = src[x*3+2], src[x*3+1], src[x*3]
		}
	}
	return &thumbImg{w, h, out}
}

func (a *App) startThumb() {
	if a.ffmpeg == "" || !a.need() {
		return
	}
	a.thumbSeq++
	seq := a.thumbSeq
	args := a.frameArgs(a.s.Cur)
	ph := int(a.rcPreview.Bottom - a.rcPreview.Top)
	wd := min(max(ph*16/9, 320), 1280)
	path, ff := a.s.Info.Path, a.ffmpeg
	go func() {
		// 仕様: docs/spec/bugs/000_preview-aspect-ratio.md
		img := grab(ff, path, args(path, wd))
		a.post(func() {
			if seq != a.thumbSeq || a.play != nil { // 再生中は、再生の絵を上書きしない
				return
			}
			if img != nil {
				a.thumb = img
				a.invalidate()
			}
			a.startStrip() // 一覧は、プレビューのあとに取得する
		})
	}()
}

func (a *App) openPlayer() {
	if !a.need() {
		return
	}
	t := fmt.Sprintf("%.3f", a.posT(a.s.Cur))
	p := a.s.Info.Path
	pf := os.Getenv("ProgramFiles")
	if pl := findExe([]string{"ffplay"}, nil); pl != "" {
		hiddenCmd(nil, pl, "-ss", t, p).Start()
	} else if pl := findExe([]string{"mpv"}, nil); pl != "" {
		hiddenCmd(nil, pl, "--start="+t, p).Start()
	} else if pl := findExe([]string{"vlc"}, []string{filepath.Join(pf, "VideoLAN", "VLC")}); pl != "" {
		hiddenCmd(nil, pl, "--start-time="+t, p).Start()
	} else {
		call(pShellExecuteW, 0, uintptr(unsafe.Pointer(w16("open"))), uintptr(unsafe.Pointer(w16(p))), 0, 0, swShowNormal)
	}
}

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

// ------------------------------------------------------------------
// ウィンドウプロシージャ
// ------------------------------------------------------------------
func (a *App) onCommand(id int) {
	switch id {
	case idOpen:
		a.onOpen()
	case idFirst:
		a.goTo(0)
	case idLast:
		a.goTo(a.posCount() - 1)
	case idBack10:
		a.step(-10)
	case idFwd10:
		a.step(10)
	case idPrev:
		a.step(-1)
	case idNext:
		a.step(1)
	case idSetIn:
		a.setIn()
	case idSetOut:
		a.setOut()
	case idAddSeg:
		a.addSeg()
	case idPlay:
		a.togglePlay()
	case idMenuPlayer:
		a.openPlayer()
	case idDelSeg:
		a.delSeg()
	case idClrSeg:
		if a.s != nil && len(a.s.Segs) > 0 {
			a.s.Segs = nil
			a.markDirty()
		}
		a.refreshList()
	case idRadioSep, idRadioJoin:
		a.markDirty()
	case idExport:
		a.onExport()
	case idCancel:
		a.cancel.Store(true)
	case idModeKeep:
		a.setMode(false)
	case idModeRemove:
		a.setMode(true)
	case idMenuOpenProj:
		a.onOpenProject()
	case idMenuSave:
		a.saveProject(false)
	case idMenuSaveAs:
		a.saveProject(true)
	case idMenuExport:
		a.onExport()
	case idMenuFindCaption:
		a.focusCaptionSearch()
	case idMenuExit:
		call(pPostMessageW, a.hwnd, wmClose, 0, 0)
	case idMenuLangJa:
		a.setLanguage("ja")
	case idMenuLangEn:
		a.setLanguage("en")
	case idMenuThumbs:
		a.toggleThumbs()
	case idMenuCaptions:
		a.toggleCaptions()
	case idSmart:
		a.setSmart(sendMsg(a.btn[idSmart], bmGetCheck, 0, 0) == 1)
	}
}

func keyDown(vk int) bool { return int16(call(pGetKeyState, uintptr(vk))) < 0 }

// preKey は、キーが押されたとき、フォーカスのある部品（区間リスト・ボタンなど）より先にショートカットを処理する
// （どこをクリックしたあとでも、同じキーで操作できるように。Mac 版と同じ）。使ったら true。
// 字幕の検索欄に入力している間は、文字の入力を優先し、Ctrl のショートカットと Esc（検索欄から抜ける）だけを処理する。
// 仕様: docs/spec/gui.md#キーボードショートカット
func (a *App) preKey(target, vk uintptr) bool {
	if !a.ready || (target != a.hwnd && call(pIsChild, a.hwnd, target) == 0) {
		return false // ダイアログなど、メインのウィンドウの外
	}
	if call(pGetFocus) == a.edSearch {
		if vk == 0x1B { // Esc: 検索欄から抜ける
			call(pSetFocus, a.hwnd)
			return true
		}
		if keyDown(vkControl) && (vk == 'O' || vk == 'S' || vk == 'E' || vk == 'F') {
			return a.onKey(vk)
		}
		return false
	}
	return a.onKey(vk)
}

// onKey は、キーボードショートカットを処理する。使ったら true。
// 仕様: docs/spec/gui.md#キーボードショートカット
func (a *App) onKey(vk uintptr) bool {
	if keyDown(vkControl) {
		switch vk {
		case 'O':
			if keyDown(vkShift) {
				a.onOpenProject()
			} else {
				a.onOpen()
			}
		case 'S':
			a.saveProject(keyDown(vkShift))
		case 'E': // 書き出し
			a.onExport()
		case 'F': // 字幕の検索欄へ
			a.focusCaptionSearch()
		case 0x25: // Ctrl+←: 前のキーフレーム（スマートカットのとき）。仕様: docs/spec/smart-cut.md#有効化と位置の指定
			a.jumpKey(-1)
		case 0x27:
			a.jumpKey(1)
		default:
			return false
		}
		return true
	}
	n := 1
	if keyDown(0x10) {
		n = 10
	}
	switch vk {
	case 0x25: // ←
		a.step(-n)
	case 0x27: // →
		a.step(n)
	case 0x24:
		a.goTo(0)
	case 0x23:
		a.goTo(a.posCount() - 1)
	case 'I':
		a.setIn()
	case 'O':
		a.setOut()
	case 'A':
		a.addSeg()
	case 0x20: // スペース: 再生 / 停止。仕様: docs/spec/playback.md#再生と停止
		a.togglePlay()
	case 0x26: // ↑: 前の字幕へ。仕様: docs/spec/captions.md#字幕の一覧から移動
		a.stepCaption(-1)
	case 0x28: // ↓: 次の字幕へ
		a.stepCaption(1)
	case 0x2E: // Delete: 区間リストで選んでいる区間を消す
		a.delSeg()
	default:
		return false
	}
	return true
}

// stepCaption は、前（dir < 0）/ 次（dir > 0）の字幕の位置へ移る。
func (a *App) stepCaption(dir int) {
	if !a.need() {
		return
	}
	a.stopPlay(false) // 止めた位置を基準に動かす
	if a.s.StepCaption(dir) {
		a.goTo(a.s.Cur)
	}
}

// focusCaptionSearch は、字幕の検索欄に移り、入っている文字を選ぶ（すぐに打ち直せるように）。
func (a *App) focusCaptionSearch() {
	call(pSetFocus, a.edSearch)
	sendMsg(a.edSearch, 0x00B1 /* EM_SETSEL */, 0, ^uintptr(0))
}

func wndProc(hwnd, msg, wp, lp uintptr) uintptr {
	a := A
	switch uint32(msg) {
	case wmEraseBkgnd:
		return 1
	case wmPaint:
		if !a.ready {
			break
		}
		a.paint()
		return 0
	case wmSize:
		if wp != 1 {
			a.layout(int(lp&0xFFFF), int((lp>>16)&0xFFFF))
		}
		return 0
	case wmGetMinMax:
		if a.dpi > 0 {
			mm := (*[10]int32)(unsafe.Pointer(lp))
			mm[6], mm[7] = int32(a.S(1100)), int32(a.S(760))
		}
		return 0
	case wmDpiChanged:
		a.dpi = int(wp >> 16 & 0xFFFF)
		a.makeFonts()
		rc := (*RECT)(unsafe.Pointer(lp))
		call(pSetWindowPos, hwnd, 0, uintptr(rc.Left), uintptr(rc.Top), uintptr(rc.Right-rc.Left), uintptr(rc.Bottom-rc.Top), 0x14)
		return 0
	case wmCtlColorStatic:
		// ファイルの情報の行は、Mac 版と同じく控えめな灰色にする
		if lp == a.lblInfo {
			call(pSetTextColor, wp, rgb(110, 110, 110))
			call(pSetBkMode, wp, 1)
			return call(pGetSysColorBrush, colorBtnFace)
		}
	case wmCommand:
		id := int(wp & 0xFFFF)
		if wp>>16 == enChange && id == idCapSearch {
			a.refreshCaptionList()
			return 0
		}
		if wp>>16 == 1 { // CBN_SELCHANGE・LBN_SELCHANGE
			switch id {
			case idCapList:
				a.onCaptionSelect()
			case idFormat:
				a.onFormatChange()
			case idCodec, idQuality, idRes:
				a.updateConvertRow()
				a.markDirty()
			}
		}
		if id >= idOpen && id <= idCancel || id >= idModeKeep && id <= idSmart || id == idPlay || id == idMenuPlayer {
			a.onCommand(id)
			call(pSetFocus, hwnd) // ボタンにフォーカスを残さずキー操作を有効に保つ
		}
		return 0
	case wmKeyDown:
		a.onKey(wp)
		return 0
	case wmMouseWheel, wmMouseHWheel:
		a.onWheel(msg == wmMouseHWheel, int(int16(wp>>16)), lp)
		return 0
	case wmLButtonDown:
		x, y := int(int16(lp&0xFFFF)), int(int16((lp>>16)&0xFFFF))
		call(pSetFocus, hwnd)
		if a.stripClick(x, y) {
			return 0
		}
		if x >= int(a.rcTL.Left) && x <= int(a.rcTL.Right) && y >= int(a.rcTL.Top) && y <= int(a.rcTL.Bottom) {
			a.dragging = true
			call(pSetCapture, hwnd)
			a.tlMouse(x)
		}
		return 0
	case wmMouseMove:
		if a.dragging {
			a.tlMouse(int(int16(lp & 0xFFFF)))
		}
		return 0
	case wmLButtonUp:
		if a.dragging {
			a.dragging = false
			call(pReleaseCapture)
		}
		return 0
	case wmTimer:
		if wp == playTimerID {
			a.onPlayTimer()
			return 0
		}
		if wp == stripAnimTimer {
			a.onStripAnim()
			return 0
		}
		if wp == 1 {
			call(pKillTimer, hwnd, 1)
			a.startThumb()
		}
		return 0
	case wmDropFiles:
		buf := make([]uint16, 32768)
		n := call(pDragQueryFileW, wp, 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
		call(pDragFinish, wp)
		if n > 0 {
			a.openAny(syscall.UTF16ToString(buf))
		}
		return 0
	case wmApp:
		for {
			select {
			case f := <-a.q:
				f()
			default:
				return 0
			}
		}
	case wmClose:
		if !a.confirmDiscard() { // 仕様: docs/spec/project-file.md#未保存の変更
			return 0
		}
		if a.busy {
			a.cancel.Store(true)
			time.Sleep(400 * time.Millisecond) // .part の後始末を待つ
		}
	case wmDestroy:
		call(pPostQuitMessage, 0)
		return 0
	}
	return call(pDefWindowProcW, hwnd, msg, wp, lp)
}

// main は、引数が CLI のコマンド（info・cut・convert・captions・--help）なら CLI として動き、
// そうでなければ画面を開く（ファイルを引数に渡されたときは、そのファイルを開く）。
// kittoku.exe は CLI でも使えるようにコンソールのアプリとして作るため、エクスプローラーから起動したときは、
// 用意されたコンソールの窓を閉じてから画面を開く（一瞬だけ黒い窓が出る）。
// 仕様: docs/spec/release.md#windows-版
// 仕様: docs/spec/cli.md
func main() {
	core.Bundled = bundledFFmpeg // 内包した ffmpeg を最初に探す
	if len(os.Args) > 1 && cli.IsCommand(os.Args[1]) {
		cli.Prog = "kittoku"
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		code := cli.Run(ctx, os.Args[1:], os.Stdout, os.Stderr)
		stop()
		os.Exit(code)
	}
	var pids [2]uint32
	if call(pGetConsoleProcessList, uintptr(unsafe.Pointer(&pids[0])), 2) == 1 {
		call(pFreeConsole) // コンソールを使っているのが自分だけ（エクスプローラーから起動した）なら閉じる
	}
	runtime.LockOSThread()
	a := A
	initLang()
	a.showThumbs = !loadSettings().HideThumbs
	a.showCaptions = !loadSettings().HideCaptions
	call(pSetProcessDPIAware)
	hInst := call(pGetModuleHandleW, 0)
	icc := INITCOMMONCONTROLSEX{Size: 8, ICC: 0xFFFF}
	call(pInitCommonControls, uintptr(unsafe.Pointer(&icc)))

	dc := call(pGetDC, 0)
	a.dpi = int(call(pGetDeviceCaps, dc, 88))
	call(pReleaseDC, 0, dc)
	if a.dpi < 96 {
		a.dpi = 96
	}
	a.ffmpeg = core.FindFFmpeg() // 内包した ffmpeg → 同じフォルダ → PATH → 一般的な場所
	a.makeFonts()

	cls := w16("KittokuWnd")
	// アプリアイコン（.exe に埋め込んだ番号 1。tools/mksyso.py）。仕様: docs/spec/release.md#アプリアイコン
	icon := func(cx, cy int) uintptr {
		return call(pLoadImageW, hInst, 1, 1 /* IMAGE_ICON */, call(pGetSystemMetrics, uintptr(cx)), call(pGetSystemMetrics, uintptr(cy)), 0)
	}
	wc := WNDCLASSEXW{
		LpfnWndProc:   syscall.NewCallback(wndProc),
		HInstance:     hInst,
		HIcon:         icon(11, 12), // SM_CXICON・SM_CYICON
		HIconSm:       icon(49, 50), // SM_CXSMICON・SM_CYSMICON
		HCursor:       call(pLoadCursorW, 0, idcArrow),
		LpszClassName: cls,
	}
	wc.CbSize = uint32(unsafe.Sizeof(wc))
	if call(pRegisterClassExW, uintptr(unsafe.Pointer(&wc))) == 0 {
		msgBox(0, i18n.T("msg.register_class_failed"), mbIconError)
		return
	}
	a.hwnd = call(pCreateWindowExW, wsExAcceptFile, uintptr(unsafe.Pointer(cls)), uintptr(unsafe.Pointer(w16(appName))),
		uintptr(wsOverlapped|wsClipChild|wsClipSibling), cwUseDefault, cwUseDefault, uintptr(a.S(1020)), uintptr(a.S(800)),
		0, 0, hInst, 0)
	if a.hwnd == 0 {
		msgBox(0, i18n.T("msg.create_window_failed"), mbIconError)
		return
	}
	a.createControls()
	a.applyTexts()
	a.ready = true
	var rc RECT
	call(pGetClientRect, a.hwnd, uintptr(unsafe.Pointer(&rc)))
	a.layout(int(rc.Right), int(rc.Bottom))
	call(pShowWindow, a.hwnd, swShowNormal)
	call(pUpdateWindow, a.hwnd)
	call(pSetFocus, a.hwnd)

	if len(os.Args) > 1 {
		a.openAny(os.Args[1])
	}

	var m MSG
	for call(pGetMessageW, uintptr(unsafe.Pointer(&m)), 0, 0, 0) != 0 {
		if m.Message == wmKeyDown && a.preKey(m.Hwnd, m.WParam) {
			continue // ショートカットとして使った（フォーカスのある部品には渡さない）
		}
		call(pTranslateMessage, uintptr(unsafe.Pointer(&m)))
		call(pDispatchMessageW, uintptr(unsafe.Pointer(&m)))
	}
}
