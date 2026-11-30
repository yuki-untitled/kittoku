package main

// スマートカットの画面（Windows 版）: スイッチ、フレーム単位の位置、ずれと作り直す量の表示、書き出し。
// 仕様: docs/spec/smart-cut.md#有効化と位置の指定
// 仕様: docs/spec/smart-cut.md#ずれと作り直す範囲の表示

import (
	"context"
	"fmt"
	"github.com/yuki-untitled/kittoku/core/smartcut"
	"path/filepath"
	"sort"
	"time"

	"github.com/yuki-untitled/kittoku/core"
	"github.com/yuki-untitled/kittoku/i18n"
)

const bsAutoCheckbox = 0x3

// 位置は、スマートカットがオフならキーフレームの境界（a.bounds）の番号、オンならフレームの番号（末尾は Len()）。

func (a *App) posCount() int {
	if a.smart && a.fr != nil {
		return a.fr.Len() + 1
	}
	return len(a.bounds)
}

func (a *App) posT(i int) float64 {
	if a.smart && a.fr != nil {
		return a.fr.Time(i)
	}
	return a.bounds[i].T
}

// posPkt は、位置のおおよそのパケット番号（大きさの見積もりに使う）。
func (a *App) posPkt(i int) int64 {
	if a.smart && a.fr != nil {
		if i >= a.fr.Len() {
			return a.info.Total
		}
		return a.fr.Disp[a.fr.KeyAtOrBefore(i)].Pkt + int64(i-a.fr.KeyAtOrBefore(i))*a.avgPktPerFrame()
	}
	return a.bounds[i].Pkt
}

func (a *App) avgPktPerFrame() int64 {
	if a.fr == nil || a.fr.Len() == 0 {
		return 0
	}
	return a.info.Total / int64(a.fr.Len())
}

// nearestPos は、時刻 t に最も近い位置。
func (a *App) nearestPos(t float64) int {
	if a.smart && a.fr != nil {
		return a.fr.Nearest(t)
	}
	k := sort.Search(len(a.bounds), func(i int) bool { return a.bounds[i].T >= t })
	if k > 0 && (k == len(a.bounds) || t-a.bounds[k-1].T < a.bounds[k].T-t) {
		k--
	}
	return k
}

// smartReason は、スマートカットを使えないときの理由（使えるなら ""）。
// 仕様: docs/spec/smart-cut.md#対応する映像
// 仕様: docs/spec/smart-cut.md#ffmpeg
func (a *App) smartReason() string {
	if a.info == nil {
		return ""
	}
	if err := smartcut.SmartSupported(a.info); err != nil {
		return err.Error()
	}
	if a.ffmpeg == "" {
		return i18n.T("err.no_ffmpeg_smart")
	}
	return ""
}

func (a *App) updateSmartButton() {
	en := uintptr(0)
	if a.info != nil && a.smartReason() == "" && !a.busy {
		en = 1
	}
	call(pEnableWindow, a.btn[idSmart], en)
	chk := uintptr(0)
	if a.smart {
		chk = 1
	}
	sendMsg(a.btn[idSmart], bmSetCheck, chk, 0)
}

// setSmart はスマートカットを切り替える。オンにするときは、フレームの一覧を読んでから、位置をフレームの番号に直す。
// オフにするときは、位置をキーフレームに合わせる（残す区間は外側、消す区間は内側へ。本編を欠けさせないため）。
func (a *App) setSmart(on bool) {
	if on == a.smart || !a.need() || a.busy {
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
			a.toFrames()
			a.smart = true
			a.afterPosChange()
		})
		return
	}
	a.toKeyframes()
	a.smart = false
	a.afterPosChange()
}

func (a *App) afterPosChange() {
	a.markDirty()
	a.updateSmartButton()
	a.refreshList()
	a.goTo(a.cur)
}

// withFrames は、フレームの一覧が無ければ読み込んでから fn を呼ぶ。
func (a *App) withFrames(fn func()) {
	if a.fr != nil {
		fn()
		return
	}
	info := a.info
	a.setBusy(true)
	setText(a.lblStatus, i18n.T("smart.loading"))
	go func() {
		fr, err := smartcut.LoadFrames(info)
		a.post(func() {
			a.setBusy(false)
			if a.info != info {
				return // 読み込み中に別のファイルを開いた
			}
			if err != nil {
				msgBox(a.hwnd, err.Error(), mbIconError)
				a.updateSmartButton()
				return
			}
			a.fr = fr
			setText(a.lblStatus, i18n.T("status.idle"))
			fn()
		})
	}()
}

// keyFrameOf は、キーフレームの境界の番号 i を、フレームの番号に直す。
func (a *App) keyFrameOf(i int) int {
	if i >= len(a.bounds)-1 {
		return a.fr.Len()
	}
	return a.fr.Nearest(a.bounds[i].T)
}

func (a *App) toFrames() {
	conv := func(i int) int { return a.keyFrameOf(i) }
	for k := range a.segs {
		a.segs[k] = [2]int{conv(a.segs[k][0]), conv(a.segs[k][1])}
	}
	a.cur, a.inB, a.outB = conv(a.cur), conv(a.inB), conv(a.outB)
}

func (a *App) toKeyframes() {
	before := func(d int) int { // d 以前のキーフレームの境界
		t := a.fr.Time(a.fr.KeyAtOrBefore(d))
		if d >= a.fr.Len() {
			return len(a.bounds) - 1
		}
		return a.nearestBound(t)
	}
	after := func(d int) int { // d 以降のキーフレームの境界
		k := a.fr.KeyAtOrAfter(d)
		if k >= a.fr.Len() {
			return len(a.bounds) - 1
		}
		return a.nearestBound(a.fr.Time(k))
	}
	var segs [][2]int
	for _, s := range a.segs {
		var r [2]int
		if a.removeMode {
			r = [2]int{after(s[0]), before(s[1])}
		} else {
			r = [2]int{before(s[0]), after(s[1])}
		}
		if r[1] > r[0] {
			segs = append(segs, r)
		}
	}
	a.segs = segs
	a.cur = a.nearestBound(a.fr.Time(a.cur))
	a.inB, a.outB = before(a.inB), after(a.outB)
	if a.outB <= a.inB {
		a.inB, a.outB = 0, len(a.bounds)-1
	}
}

func (a *App) nearestBound(t float64) int {
	k := sort.Search(len(a.bounds), func(i int) bool { return a.bounds[i].T >= t-0.0005 })
	return min(k, len(a.bounds)-1)
}

// jumpKey は、スマートカットのとき、前（dir < 0）/ 次（dir > 0）のキーフレームへ移る。
func (a *App) jumpKey(dir int) {
	a.stopPlay(false) // 止めた位置を基準に動かす
	if !a.smart || a.fr == nil {
		a.step(dir)
		return
	}
	if dir < 0 {
		a.goTo(a.fr.KeyAtOrBefore(a.cur - 1))
	} else {
		a.goTo(a.fr.KeyAtOrAfter(a.cur + 1))
	}
}

// keyOffsetText は、位置 d の、直前のキーフレームとのずれ（例: 「キーフレーム +0.267 秒（8 フレーム）」）。
// 仕様: docs/spec/smart-cut.md#ずれと作り直す範囲の表示
func (a *App) keyOffsetText(d int) string {
	if a.fr.IsKey(d) {
		return i18n.T("smart.on_key")
	}
	k := a.fr.KeyAtOrBefore(d)
	return i18n.T("smart.key_offset", fmt.Sprintf("%.3f", a.fr.Time(d)-a.fr.Time(k)), d-k)
}

// rebuildText は、書き出したときに作り直す部分の合計の長さと、全体に占める割合。
func (a *App) rebuildText() string {
	var n, total int
	for _, r := range a.exportRanges() {
		n += a.fr.RebuildEstimate(r[0], r[1])
		total += r[1] - r[0]
	}
	if total == 0 {
		return ""
	}
	sec := float64(n) * float64(a.fr.FrameDur) / 90000
	return i18n.T("smart.rebuild", fmt.Sprintf("%.2f", sec), fmt.Sprintf("%.1f", 100*float64(n)/float64(total)))
}

// smartExport は、スマートカットで書き出す。jobs ごとに、フレームの区間をつなげて書く。
func (a *App) smartExport(jobs []smartJob, psize int, done func(outs []string, err error)) {
	info, fr, ff := a.info, a.fr, a.ffmpeg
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
