package main

// ウィンドウのメッセージの処理・キーボードショートカット・起動（main）。仕様: docs/spec/gui.md

import (
	"context"
	"github.com/yuki-untitled/kittoku/core"
	"github.com/yuki-untitled/kittoku/i18n"
	"github.com/yuki-untitled/kittoku/internal/cli"
	"os"
	"os/signal"
	"runtime"
	"syscall"
	"time"
	"unsafe"
)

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
