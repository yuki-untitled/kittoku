package main

// プロジェクトファイルの保存・読み込みと、「ファイル」メニュー（Windows 版）。
// 仕様: docs/spec/project-file.md
// 仕様: docs/spec/gui.md#メニュー

import (
	"github.com/yuki-untitled/kittoku/core/project"
	"path/filepath"
	"strings"
	"unsafe"

	"github.com/yuki-untitled/kittoku/i18n"
)

var (
	pCreateMenu      = user32.NewProc("CreateMenu")
	pCreatePopupMenu = user32.NewProc("CreatePopupMenu")
	pAppendMenuW     = user32.NewProc("AppendMenuW")
	pSetMenu         = user32.NewProc("SetMenu")
	pGetMenu         = user32.NewProc("GetMenu")
	pDestroyMenu     = user32.NewProc("DestroyMenu")
	pDrawMenuBar     = user32.NewProc("DrawMenuBar")
)

const (
	mfString    = 0x0
	mfPopup     = 0x10
	mfSeparator = 0x800
	mfChecked   = 0x8
	mbOKCancel  = 0x1
	idOK        = 1
	vkControl   = 0x11
	vkShift     = 0x10
)

func projFilter() string {
	return i18n.T("filter.project") + " (*.ktk)|*.ktk|" + i18n.T("filter.all") + " (*.*)|*.*"
}

// createMenu はメニューバーを作り直す（言語を切り替えたときにも呼ぶ）。
// 仕様: docs/spec/gui.md#メニュー
// 仕様: docs/spec/i18n.md#切り替え
func (a *App) createMenu() {
	add := func(m uintptr, flags uintptr, id int, s string) {
		call(pAppendMenuW, m, flags, uintptr(id), uintptr(unsafe.Pointer(w16(s))))
	}
	file := call(pCreatePopupMenu)
	add(file, mfString, idOpen, i18n.T("menu.open"))
	add(file, mfString, idMenuOpenProj, i18n.T("menu.open_project"))
	call(pAppendMenuW, file, mfSeparator, 0, 0)
	add(file, mfString, idMenuSave, i18n.T("menu.save"))
	add(file, mfString, idMenuSaveAs, i18n.T("menu.save_as"))
	call(pAppendMenuW, file, mfSeparator, 0, 0)
	add(file, mfString, idMenuExit, i18n.T("menu.exit"))

	lang := call(pCreatePopupMenu)
	for _, l := range languages {
		flags := uintptr(mfString)
		if l.code == i18n.Lang() {
			flags |= mfChecked
		}
		add(lang, flags, l.id, l.name)
	}

	view := call(pCreatePopupMenu)
	add(view, mfString, idMenuPlayer, i18n.T("menu.player")) // 仕様: docs/spec/gui.md#外部プレーヤーで確認
	call(pAppendMenuW, view, mfSeparator, 0, 0)
	thumbs := uintptr(mfString)
	if a.showThumbs {
		thumbs |= mfChecked
	}
	add(view, thumbs, idMenuThumbs, i18n.T("menu.thumbs"))
	caps := uintptr(mfString)
	if a.showCaptions {
		caps |= mfChecked
	}
	add(view, caps, idMenuCaptions, i18n.T("menu.captions"))

	bar := call(pCreateMenu)
	call(pAppendMenuW, bar, mfPopup, file, uintptr(unsafe.Pointer(w16(i18n.T("menu.file")))))
	call(pAppendMenuW, bar, mfPopup, view, uintptr(unsafe.Pointer(w16(i18n.T("menu.view")))))
	call(pAppendMenuW, bar, mfPopup, lang, uintptr(unsafe.Pointer(w16(langMenuTitle))))
	old := call(pGetMenu, a.hwnd)
	call(pSetMenu, a.hwnd, bar)
	if old != 0 {
		call(pDestroyMenu, old)
	}
	call(pDrawMenuBar, a.hwnd)
}

// updateTitle は、プロジェクト（無ければ元ファイル）の名前と、未保存の印をタイトルに出す。
func (a *App) updateTitle() {
	name := ""
	switch {
	case a.projPath != "":
		name = filepath.Base(a.projPath)
	case a.info != nil:
		name = filepath.Base(a.info.Path)
	}
	t := appName
	if name != "" {
		t = name + " - " + appName
	}
	if a.dirty {
		t = "*" + t
	}
	setText(a.hwnd, t)
}

// markDirty は、モード・区間リスト・出力の設定が変わったときに呼ぶ。
// 仕様: docs/spec/project-file.md#未保存の変更
func (a *App) markDirty() {
	if a.need() && !a.dirty {
		a.dirty = true
		a.updateTitle()
	}
}

// confirmDiscard は、未保存の変更があれば保存するかを尋ねる。続けてよければ true。
func (a *App) confirmDiscard() bool {
	if !a.dirty || !a.need() {
		return true
	}
	switch msgBox(a.hwnd, i18n.T("msg.unsaved"), mbYesNoCancel|mbIconWarn) {
	case idYes:
		return a.saveProject(false)
	case idNo:
		return true
	}
	return false
}

func (a *App) outFormatIndex() int {
	fi := int(int32(sendMsg(a.cmbFmt, cbGetCurSel, 0, 0)))
	if fi < 0 || fi >= len(outFormats) {
		fi = 0
	}
	return fi
}

// saveProject は、いまの状態をプロジェクトに保存する。as なら保存先を必ず尋ねる。保存できたら true。
// 仕様: docs/spec/project-file.md#保存
func (a *App) saveProject(as bool) bool {
	if !a.need() {
		msgBox(a.hwnd, i18n.T("msg.nothing_to_save"), mbIconWarn)
		return false
	}
	path := a.projPath
	if as || path == "" {
		src := a.info.Path
		initial := filepath.Join(filepath.Dir(src), strings.TrimSuffix(filepath.Base(src), filepath.Ext(src))+project.ProjectExt)
		if a.projPath != "" {
			initial = a.projPath
		}
		path = fileDialog(a.hwnd, true, i18n.T("dlg.save_project"), projFilter(), initial, strings.TrimPrefix(project.ProjectExt, "."))
		if path == "" {
			return false
		}
	}
	p := &project.Project{
		Mode:   project.ModeKeep,
		Output: project.ProjectOutput{Format: outFormats[a.outFormatIndex()].id, Join: sendMsg(a.btn[idRadioJoin], bmGetCheck, 0, 0) == 1},
	}
	if a.removeMode {
		p.Mode = project.ModeRemove
	}
	if co := a.convertOptions(); outFormats[a.outFormatIndex()].id == "mp4" {
		p.Output.Codec, p.Output.Quality, p.Output.HD720 = co.Codec, co.Quality, co.HD720
	}
	// スマートカットのときは、フレーム単位の位置を保存する。仕様: docs/spec/project-file.md#保存する内容
	p.Smart = a.smart && a.fr != nil
	for _, s := range a.segs {
		if p.Smart {
			p.Segments = append(p.Segments, project.NewFrameSegment(a.fr, s[0], s[1]))
		} else {
			p.Segments = append(p.Segments, project.NewSegment(a.bounds, s[0], s[1]))
		}
	}
	if err := project.SaveProject(path, a.info.Path, p); err != nil {
		msgBox(a.hwnd, i18n.T("msg.save_failed", err), mbIconError)
		return false
	}
	a.projPath, a.dirty = path, false
	a.updateTitle()
	return true
}

func (a *App) onOpenProject() {
	if a.busy || !a.confirmDiscard() {
		return
	}
	if p := fileDialog(a.hwnd, false, i18n.T("dlg.open_project"), projFilter(), "", ""); p != "" {
		a.openProject(p)
	}
}

// openProject はプロジェクトを読み、元ファイルを開いて、区間と設定を戻す。
// 仕様: docs/spec/project-file.md#読み込み
func (a *App) openProject(proj string) {
	if a.busy {
		return
	}
	p, err := project.LoadProject(proj)
	if err != nil {
		msgBox(a.hwnd, err.Error(), mbIconError)
		return
	}
	src := p.FindSource(proj)
	relocated := false
	if src == "" {
		msgBox(a.hwnd, i18n.T("msg.source_missing", p.Source.AbsPath), mbIconWarn)
		src = fileDialog(a.hwnd, false, i18n.T("dlg.pick_source"), tsFilter(), "", "")
		if src == "" {
			return
		}
		relocated = true
	}
	ok, err := p.SourceMatches(src)
	if err != nil {
		msgBox(a.hwnd, err.Error(), mbIconError)
		return
	}
	if !ok && msgBox(a.hwnd, i18n.T("msg.source_differs"), mbOKCancel|mbIconWarn) != idOK {
		return
	}
	a.openSource(src, func() {
		a.removeMode = p.Mode == project.ModeRemove
		if p.Smart && a.smartReason() == "" {
			// フレーム単位の位置を戻すため、フレームの一覧を読んでからスマートカットをオンにする
			a.withFrames(func() {
				a.smart = true
				a.segs = p.FrameRanges(a.fr)
				a.cur, a.inB, a.outB = 0, 0, a.fr.Len()
				a.updateSmartButton()
				a.refreshList()
				a.goTo(0)
			})
		} else {
			a.segs = p.BoundaryRanges(a.bounds)
		}
		a.syncModeRadios()
		j := uintptr(0)
		if p.Output.Join {
			j = 1
		}
		sendMsg(a.btn[idRadioJoin], bmSetCheck, j, 0)
		sendMsg(a.btn[idRadioSep], bmSetCheck, 1-j, 0)
		for i, f := range outFormats {
			if f.id == p.Output.Format {
				sendMsg(a.cmbFmt, cbSetCurSel, uintptr(i), 0)
			}
		}
		for i, c := range convCodecs {
			if c == p.Output.Codec {
				sendMsg(a.cmbCodec, cbSetCurSel, uintptr(i), 0)
			}
		}
		for i, q := range convQuality {
			if q == p.Output.Quality {
				sendMsg(a.cmbQuality, cbSetCurSel, uintptr(i), 0)
			}
		}
		if p.Output.HD720 {
			sendMsg(a.cmbRes, cbSetCurSel, 1, 0)
		} else {
			sendMsg(a.cmbRes, cbSetCurSel, 0, 0)
		}
		a.updateConvertRow()
		a.projPath = proj
		a.dirty = relocated // 元ファイルの場所を選び直したら、保存し直せるように未保存にする
		a.refreshList()
		a.updateTitle()
	})
}

// openAny は、.ktk ならプロジェクトとして、それ以外は録画として開く（ドロップ・起動時の引数）。
func (a *App) openAny(path string) {
	if a.busy || !a.confirmDiscard() {
		return
	}
	if strings.EqualFold(filepath.Ext(path), project.ProjectExt) {
		a.openProject(path)
		return
	}
	a.openPath(path)
}
