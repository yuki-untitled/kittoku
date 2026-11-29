package main

// MP4 への入れ替え・変換（Windows 版の画面）: かんたん設定の行、書き出す前の目安と警告、進捗と残り時間。
// 仕様: docs/spec/convert.md

import (
	"context"
	"path/filepath"
	"time"
	"unsafe"

	"github.com/yuki-untitled/kittoku/core"
	"github.com/yuki-untitled/kittoku/i18n"
)

var (
	convCodecs  = []string{"h264", "hevc", "av1"}
	convQuality = []string{"high", "standard", "small"}
)

func isMP4(id string) bool { return id == "mp4" || id == "mp4-remux" }

func (a *App) createConvertControls() {
	a.lblConv = a.mk("STATIC", "", ssLeft|ssNoPrefix, 0)
	a.cmbCodec = a.mk("COMBOBOX", "", cbsDropList|wsVScroll|wsTabStop, idCodec)
	a.cmbQuality = a.mk("COMBOBOX", "", cbsDropList|wsVScroll|wsTabStop, idQuality)
	a.cmbRes = a.mk("COMBOBOX", "", cbsDropList|wsVScroll|wsTabStop, idRes)
	a.lblCodecNote = a.mk("STATIC", "", ssLeft|ssNoPrefix|ssEndEllipsis, 0)
}

func (a *App) layoutConvert(m, y, w int) {
	S := a.S
	mv := func(hd uintptr, x, yy, ww, hh int) {
		call(pMoveWindow, hd, uintptr(x), uintptr(yy), uintptr(ww), uintptr(hh), 1)
	}
	mv(a.lblConv, m, y+S(5), S(60), S(22))
	mv(a.cmbCodec, m+S(64), y, S(130), S(200))
	mv(a.cmbQuality, m+S(200), y, S(110), S(200))
	mv(a.cmbRes, m+S(316), y, S(120), S(200))
	mv(a.lblCodecNote, m+S(444), y+S(5), w-2*m-S(444), S(22))
}

// fillCombo は、コンボボックスの中身を、いまの言語の文言で入れ直す（選択は保つ）。
func fillCombo(h uintptr, keys []string) {
	sel := int(int32(sendMsg(h, cbGetCurSel, 0, 0)))
	sendMsg(h, cbResetContent, 0, 0)
	for _, k := range keys {
		call(pSendMessageW, h, cbAddString, 0, uintptr(unsafe.Pointer(w16(i18n.T(k)))))
	}
	if sel < 0 {
		sel = 0
	}
	sendMsg(h, cbSetCurSel, uintptr(sel), 0)
}

func (a *App) applyConvertTexts() {
	setText(a.lblConv, i18n.T("label.convert"))
	fillCombo(a.cmbCodec, []string{"codec.h264", "codec.hevc", "codec.av1"})
	if int(int32(sendMsg(a.cmbQuality, cbGetCurSel, 0, 0))) < 0 {
		defer sendMsg(a.cmbQuality, cbSetCurSel, 1, 0) // 既定は「標準」
	}
	fillCombo(a.cmbQuality, []string{"quality.high", "quality.standard", "quality.small"})
	fillCombo(a.cmbRes, []string{"res.orig", "res.720"})
	a.updateConvertRow()
}

func comboIndex(h uintptr, n int) int {
	i := int(int32(sendMsg(h, cbGetCurSel, 0, 0)))
	if i < 0 || i >= n {
		return 0
	}
	return i
}

// convertOptions は、画面で選んだ MP4 の設定。
func (a *App) convertOptions() core.ConvertOptions {
	return core.ConvertOptions{
		FFmpeg:  a.ffmpeg,
		Remux:   outFormats[a.outFormatIndex()].id == "mp4-remux",
		Codec:   convCodecs[comboIndex(a.cmbCodec, 3)],
		Quality: convQuality[comboIndex(a.cmbQuality, 3)],
		HD720:   comboIndex(a.cmbRes, 2) == 1,
	}
}

// updateConvertRow は、「MP4（変換）」を選んでいるときだけ、かんたん設定の行を出す。コーデックの特徴も出す。
// 仕様: docs/spec/convert.md#かんたん設定既定の画面
func (a *App) updateConvertRow() {
	show := uintptr(0)
	if outFormats[a.outFormatIndex()].id == "mp4" {
		show = 5 // SW_SHOW
	}
	for _, h := range []uintptr{a.lblConv, a.cmbCodec, a.cmbQuality, a.cmbRes, a.lblCodecNote} {
		call(pShowWindow, h, show)
	}
	notes := []string{"codec.h264_note", "codec.hevc_note", "codec.av1_note"} // convCodecs と同じ順
	setText(a.lblCodecNote, i18n.T(notes[comboIndex(a.cmbCodec, 3)]))
}

// onFormatChange は、出力形式を選び直したとき。入れ替えできない映像なら、理由を出して変換に切り替える。
// 仕様: docs/spec/convert.md#mp4-に入れ替え再エンコードなし
func (a *App) onFormatChange() {
	id := outFormats[a.outFormatIndex()].id
	if isMP4(id) && a.ffmpeg == "" {
		msgBox(a.hwnd, i18n.T("err.no_ffmpeg_convert"), mbIconWarn)
		sendMsg(a.cmbFmt, cbSetCurSel, 0, 0)
	} else if id == "mp4-remux" && a.info != nil {
		reason := ""
		if err := core.CanRemux(a.info); err != nil {
			reason = err.Error()
		} else if a.smart {
			reason = i18n.T("msg.smart_no_remux")
		}
		if reason != "" {
			msgBox(a.hwnd, reason, mbIconWarn)
			a.selectFormat("mp4")
		}
	}
	a.updateConvertRow()
	a.markDirty()
}

func (a *App) selectFormat(id string) {
	for i, f := range outFormats {
		if f.id == id {
			sendMsg(a.cmbFmt, cbSetCurSel, uintptr(i), 0)
		}
	}
}

type convJob struct {
	out    string
	ranges []core.TimeRange
}

// exportMP4 は、目安と警告を出して確かめてから、MP4 に書き出す。
func (a *App) exportMP4(jobs []convJob, finish func(outs []string, err error)) {
	info, opt := a.info, a.convertOptions()
	if a.smart && opt.Remux {
		msgBox(a.hwnd, i18n.T("msg.smart_no_remux"), mbIconWarn)
		return
	}
	var all []core.TimeRange
	for _, j := range jobs {
		all = append(all, j.ranges...)
	}
	a.setBusy(true)
	a.cancel.Store(false)
	setText(a.lblStatus, i18n.T("convert.estimating"))
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		for !a.cancel.Load() && ctx.Err() == nil {
			sleepShort()
		}
		cancel()
	}()
	go func() {
		si, perr := core.ProbeSource(ctx, opt.FFmpeg, info.Path)
		est, eerr := core.EstimateConvert(ctx, info, all, opt)
		a.post(func() {
			if ctx.Err() != nil {
				cancel()
				finish(nil, core.ErrCancel)
				return
			}
			if perr != nil || eerr != nil {
				cancel()
				err := perr
				if err == nil {
					err = eerr
				}
				finish(nil, err)
				return
			}
			// 書き出す前に、目安と、失われるものを確かめる。仕様: docs/spec/convert.md#失われるものの事前の警告
			msg := i18n.T("msg.convert_confirm", core.FmtSize(est.Bytes), fmtDuration(est.Elapsed))
			if si.LosesData() {
				msg = i18n.T("msg.loses_data") + "\n\n" + msg
			}
			if msgBox(a.hwnd, msg, mbOKCancel|mbIconInfo) != idOK {
				cancel()
				a.setBusy(false)
				setText(a.lblStatus, i18n.T("status.idle"))
				return
			}
			go a.runConvert(ctx, cancel, info, opt, jobs, finish)
		})
	}()
}

func (a *App) runConvert(ctx context.Context, cancel func(), info *core.TSInfo, opt core.ConvertOptions, jobs []convJob, finish func([]string, error)) {
	defer cancel()
	var outs []string
	var err error
	gaiji := 0
	start := time.Now()
	for n, j := range jobs {
		nn, name := n, filepath.Base(j.out)
		last := -1
		var res core.ConvertResult
		res, err = core.Convert(ctx, info, j.ranges, j.out, opt, func(p float64) {
			if v := int(p * 200); v != last {
				last = v
				total := (float64(nn) + p) / float64(len(jobs))
				eta := ""
				if total > 0.02 {
					eta = fmtDuration(time.Duration(float64(time.Since(start)) * (1 - total) / total))
				}
				a.post(func() {
					a.setProgress(total)
					s := i18n.T("status.exporting", nn+1, len(jobs), name)
					if eta != "" {
						s = i18n.T("status.exporting_eta", nn+1, len(jobs), name, eta)
					}
					setText(a.lblStatus, s)
				})
			}
		})
		if err != nil {
			break
		}
		gaiji += res.Gaiji
		outs = append(outs, j.out)
	}
	a.post(func() {
		finish(outs, err)
		if err == nil && gaiji > 0 { // 外字を置き換えた字幕の数を知らせる。仕様: docs/spec/captions.md#mp4-に字幕を残す
			msgBox(a.hwnd, i18n.T("msg.captions_gaiji", gaiji), mbIconInfo)
		}
	})
}

// fmtDuration は、「約 3 分」「約 40 秒」のような、おおよその長さ。
func fmtDuration(d time.Duration) string {
	if d >= time.Minute {
		return i18n.T("dur.min", int(d.Minutes()+0.5))
	}
	return i18n.T("dur.sec", max(1, int(d.Seconds()+0.5)))
}

// timeRanges は、位置の番号の組を、時刻の区間に直す。
func (a *App) timeRanges(idx [][2]int) []core.TimeRange {
	var out []core.TimeRange
	for _, r := range idx {
		out = append(out, core.TimeRange{Start: a.posT(r[0]), End: a.posT(r[1])})
	}
	return out
}
