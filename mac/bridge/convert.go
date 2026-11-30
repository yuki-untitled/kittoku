package main

// MP4 への入れ替え・変換（Mac 版）: 選べるかの確かめ、書き出す前の目安と警告、進捗と残り時間。
// 仕様: docs/spec/convert.md

import (
	"errors"
	"github.com/yuki-untitled/kittoku/core/convert"
	"path/filepath"
	"time"

	"github.com/yuki-untitled/kittoku/core"
	"github.com/yuki-untitled/kittoku/i18n"
	"github.com/yuki-untitled/kittoku/internal/editor"
)

// formatCheck は、出力形式を選んだときに、その形式を使えるかを確かめる。
// 使えなければ、理由（reason）と、代わりに選ぶ形式（switchTo）を返す。
// 仕様: docs/spec/convert.md#mp4-に入れ替え再エンコードなし
// 仕様: docs/spec/convert.md#ffmpeg
func (b *bridge) formatCheck(r request) any {
	if !editor.IsMP4(r.Format) {
		return map[string]any{}
	}
	if b.ffmpeg == "" {
		return map[string]any{"reason": i18n.T("err.no_ffmpeg_convert"), "switchTo": "same"}
	}
	if r.Format == "mp4-remux" && b.s != nil {
		if err := convert.CanRemux(b.s.Info); err != nil {
			return map[string]any{"reason": err.Error(), "switchTo": "mp4"}
		}
		if b.s.Smart && b.s.Frames != nil {
			return map[string]any{"reason": i18n.T("msg.smart_no_remux"), "switchTo": "mp4"}
		}
	}
	return map[string]any{}
}

// convertOptions は、要求の MP4 の設定。
func (b *bridge) convertOptions(r request) convert.ConvertOptions {
	return convert.ConvertOptions{FFmpeg: b.ffmpeg, Remux: r.Format == "mp4-remux", Codec: r.Codec, Quality: r.Quality, HD720: r.HD720}
}

type convJob struct {
	out    string
	ranges []core.TimeRange
}

// convJobs は、書き出すファイルと、それぞれの時刻の区間。
func (b *bridge) convJobs(r request) ([]convJob, error) {
	s := b.s
	ranges := s.ExportRanges()
	if len(ranges) == 0 || r.Out == "" {
		return nil, errors.New(i18n.T("msg.nothing_to_export"))
	}
	if b.ffmpeg == "" {
		return nil, errors.New(i18n.T("err.no_ffmpeg_convert"))
	}
	if reason, _ := b.formatCheck(r).(map[string]any)["reason"].(string); reason != "" {
		return nil, errors.New(reason)
	}
	var jobs []convJob
	for _, jb := range editor.PlanJobs(r.Out, ranges, r.Join) {
		jobs = append(jobs, convJob{jb.Out, s.TimeRanges(jb.Segs)})
	}
	return jobs, nil
}

// startEstimate は、録画の数か所を試しに変換して、目安の大きさと処理時間を求める（仕事）。
// 結果の message は、書き出す前に確かめる文（データ放送が失われるなら、その警告も含む）。
// 仕様: docs/spec/convert.md#使い方
// 仕様: docs/spec/convert.md#失われるものの事前の警告
func (b *bridge) startEstimate(r request) (any, error) {
	jobs, err := b.convJobs(r)
	if err != nil {
		return nil, err
	}
	var all []core.TimeRange
	for _, j := range jobs {
		all = append(all, j.ranges...)
	}
	id, j, ctx := b.newJob()
	j.status = i18n.T("convert.estimating")
	info, opt := b.s.Info, b.convertOptions(r)
	go func() {
		si, err := convert.ProbeSource(ctx, opt.FFmpeg, info.Path)
		var est *convert.ConvertEstimate
		if err == nil {
			est, err = convert.EstimateConvert(ctx, info, all, opt)
		}
		b.update(func() {
			j.done, j.err = true, err
			if ctx.Err() != nil {
				j.err = core.ErrCancel
			}
			if j.err != nil {
				return
			}
			msg := i18n.T("msg.convert_confirm", core.FmtSize(est.Bytes), editor.FmtDuration(est.Elapsed))
			if si.LosesData() {
				msg = i18n.T("msg.loses_data") + "\n\n" + msg
			}
			j.result = map[string]any{"message": msg, "bytes": est.Bytes, "seconds": est.Elapsed.Seconds()}
		})
	}()
	return map[string]any{"job": id}, nil
}

// startConvert は、MP4 に入れ替え・変換する（仕事）。進捗と残り時間を出し、中止できる。
// 中止・失敗したときに途中のファイルを残さないのは core.Convert が受け持つ。
// 仕様: docs/spec/convert.md#かんたん設定既定の画面
func (b *bridge) startConvert(r request) (any, error) {
	jobs, err := b.convJobs(r)
	if err != nil {
		return nil, err
	}
	id, j, ctx := b.newJob()
	info, opt := b.s.Info, b.convertOptions(r)
	go func() {
		var outs []string
		var err error
		gaiji := 0
		start := time.Now()
		for n, jb := range jobs {
			name := filepath.Base(jb.out)
			b.update(func() { j.status = i18n.T("status.exporting", n+1, len(jobs), name) })
			var res convert.ConvertResult
			res, err = convert.Convert(ctx, info, jb.ranges, jb.out, opt, func(p float64) {
				total := (float64(n) + p) / float64(len(jobs))
				st := i18n.T("status.exporting", n+1, len(jobs), name)
				if total > 0.02 {
					eta := editor.FmtDuration(time.Duration(float64(time.Since(start)) * (1 - total) / total))
					st = i18n.T("status.exporting_eta", n+1, len(jobs), name, eta)
				}
				b.update(func() { j.progress, j.status = total, st })
			})
			if err != nil {
				if ctx.Err() != nil {
					err = core.ErrCancel
				}
				break
			}
			gaiji += res.Gaiji
			outs = append(outs, jb.out)
		}
		b.update(func() {
			j.done, j.err = true, err
			if err == nil {
				msg := i18n.T("msg.export_done", joinLines(outs))
				if gaiji > 0 { // 外字を置き換えた字幕の数を知らせる。仕様: docs/spec/captions.md#mp4-に字幕を残す
					msg += "\n\n" + i18n.T("msg.captions_gaiji", gaiji)
				}
				j.result = map[string]any{"outs": outs, "message": msg}
			} else if !errors.Is(err, core.ErrCancel) {
				j.err = errors.New(i18n.T("msg.export_failed", err))
			}
		})
	}()
	return map[string]any{"job": id}, nil
}
