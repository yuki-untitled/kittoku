package main

// スマートカットの画面（Windows 版）: スイッチ、フレーム単位の位置、ずれと作り直す量の表示、書き出し。
// 仕様: docs/spec/smart-cut.md#有効化と位置の指定
// 仕様: docs/spec/smart-cut.md#ずれと作り直す範囲の表示

import (
	"context"
	"github.com/yuki-untitled/kittoku/core/smartcut"
	"path/filepath"
	"time"

	"github.com/yuki-untitled/kittoku/core"
	"github.com/yuki-untitled/kittoku/i18n"
)

const bsAutoCheckbox = 0x3

// 位置・範囲・区間・スマートカットの切り替えは、Mac 版と同じ internal/editor が受け持つ。ここは画面とのつなぎだけ。
// 位置は、スマートカットがオフならキーフレームの境界の番号、オンならフレームの番号（末尾は Frames.Len()）。

// need は、録画を開いていて、操作できるか。
func (a *App) need() bool { return a.s != nil && len(a.s.Bounds) > 0 }

// smartOn は、スマートカットがオンで、位置がフレームの番号になっているか。
func (a *App) smartOn() bool { return a.s != nil && a.s.SmartOn() }

func (a *App) posCount() int              { return a.s.PosCount() }
func (a *App) posT(i int) float64         { return a.s.PosT(i) }
func (a *App) posPkt(i int) int64         { return a.s.PosPkt(i) }
func (a *App) nearestPos(t float64) int   { return a.s.NearestPos(t) }
func (a *App) exportRanges() [][2]int     { return a.s.ExportRanges() }
func (a *App) keyOffsetText(d int) string { return a.s.KeyOffsetText(d) }

// smartReason は、スマートカットを使えないときの理由（使えるなら ""）。
// 仕様: docs/spec/smart-cut.md#対応する映像
// 仕様: docs/spec/smart-cut.md#ffmpeg
func (a *App) smartReason() string {
	if a.s == nil {
		return ""
	}
	return a.s.SmartReason(a.ffmpeg)
}

func (a *App) updateSmartButton() {
	en := uintptr(0)
	if a.s != nil && a.smartReason() == "" && !a.busy {
		en = 1
	}
	call(pEnableWindow, a.btn[idSmart], en)
	chk := uintptr(0)
	if a.smartOn() {
		chk = 1
	}
	sendMsg(a.btn[idSmart], bmSetCheck, chk, 0)
}

// setSmart はスマートカットを切り替える。オンにするときは、フレームの一覧を読んでから切り替える。
// 仕様: docs/spec/smart-cut.md#有効化と位置の指定
func (a *App) setSmart(on bool) {
	if on == a.smartOn() || !a.need() || a.busy {
		a.updateSmartButton()
		return
	}
	if on {
		if r := a.smartReason(); r != "" {
			setText(a.lblStatus, r)
			a.updateSmartButton()
			return
		}
		a.withFrames(func() {
			a.s.SetSmart(true)
			a.afterPosChange()
		})
		return
	}
	a.s.SetSmart(false)
	a.afterPosChange()
}

func (a *App) afterPosChange() {
	a.markDirty()
	a.updateSmartButton()
	a.refreshList()
	a.goTo(a.s.Cur)
}

// withFrames は、フレームの一覧が無ければ読み込んでから fn を呼ぶ。
func (a *App) withFrames(fn func()) {
	if a.s.Frames != nil {
		fn()
		return
	}
	s := a.s
	a.setBusy(true)
	setText(a.lblStatus, i18n.T("smart.loading"))
	go func() {
		fr, err := smartcut.LoadFrames(s.Info)
		a.post(func() {
			a.setBusy(false)
			if a.s != s {
				return // 読み込み中に別のファイルを開いた
			}
			if err != nil {
				msgBox(a.hwnd, err.Error(), mbIconError)
				a.updateSmartButton()
				return
			}
			s.Frames = fr
			setText(a.lblStatus, i18n.T("status.idle"))
			fn()
		})
	}()
}

// jumpKey は、スマートカットのとき、前（dir < 0）/ 次（dir > 0）のキーフレームへ移る。オフなら 1 つ動く。
// 仕様: docs/spec/smart-cut.md#有効化と位置の指定
func (a *App) jumpKey(dir int) {
	if !a.need() {
		return
	}
	a.stopPlay(false) // 止めた位置を基準に動かす
	a.s.JumpKey(dir)
	a.goTo(a.s.Cur)
}

// smartExport は、スマートカットで書き出す。jobs ごとに、フレームの区間をつなげて書く。
func (a *App) smartExport(jobs []smartJob, psize int, done func(outs []string, err error)) {
	info, fr, ff := a.s.Info, a.s.Frames, a.ffmpeg
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		// 「中止」ボタンで止める
		for !a.cancel.Load() && ctx.Err() == nil {
			sleepShort()
		}
		cancel()
	}()
	go func() {
		defer cancel()
		var outs []string
		var err error
		for n, j := range jobs {
			nn := n
			a.post(func() {
				setText(a.lblStatus, i18n.T("status.exporting", nn+1, len(jobs), baseName(j.out)))
			})
			last := -1
			_, err = smartcut.SmartExport(ctx, info, fr, j.segs, j.out, psize, smartcut.SmartOptions{FFmpeg: ff}, func(p float64) {
				if v := int(p * 200); v != last {
					last = v
					a.post(func() { a.setProgress((float64(nn) + p) / float64(len(jobs))) })
				}
			})
			if err != nil {
				if ctx.Err() != nil {
					err = core.ErrCancel
				}
				break
			}
			outs = append(outs, j.out)
		}
		a.post(func() { done(outs, err) })
	}()
}

type smartJob struct {
	out  string
	segs [][2]int
}

func sleepShort() { time.Sleep(100 * time.Millisecond) }

func baseName(p string) string { return filepath.Base(p) }
