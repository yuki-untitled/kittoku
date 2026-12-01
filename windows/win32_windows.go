package main

// Win32 の呼び出し（標準ライブラリの syscall だけを使う）: DLL の関数・定数・構造体と、小さな道具。

import (
	"github.com/yuki-untitled/kittoku/i18n"
	"strings"
	"syscall"
	"unicode/utf16"
	"unsafe"
)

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
