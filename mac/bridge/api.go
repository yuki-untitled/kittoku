package main

// Mac 版の画面（Swift）から Go の core を使うための橋渡し。要求も応答も JSON。
// 時間のかかる処理（解析・書き出し）は「仕事」として始め、画面が進み具合を問い合わせる（poll）。
// 仕様: docs/spec/gui.md
// 仕様: docs/spec/release.md#mac-版

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/yuki-untitled/kittoku/core/captions"
	"github.com/yuki-untitled/kittoku/core/project"
	"github.com/yuki-untitled/kittoku/core/smartcut"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"

	"github.com/yuki-untitled/kittoku/core"
	"github.com/yuki-untitled/kittoku/i18n"
	"github.com/yuki-untitled/kittoku/internal/editor"
)

type request struct {
	Op     string  `json:"op"`
	Lang   string  `json:"lang,omitempty"`
	Path   string  `json:"path,omitempty"`
	Pos    int     `json:"pos,omitempty"`
	D      int     `json:"d,omitempty"`
	T      float64 `json:"t,omitempty"`
	Width  int     `json:"width,omitempty"`
	Index  int     `json:"index,omitempty"`
	Remove bool    `json:"remove,omitempty"`
	Invert bool    `json:"invert,omitempty"`
	On     bool    `json:"on,omitempty"`
	Out    string  `json:"out,omitempty"`
	Join   bool    `json:"join,omitempty"`
	Format string  `json:"format,omitempty"`
	ID     int     `json:"id,omitempty"`
	Bundle string  `json:"bundle,omitempty"` // .app の中の ffmpeg を探す場所
	Query  string  `json:"query,omitempty"`
	W      float64 `json:"w,omitempty"`
	H      float64 `json:"h,omitempty"`
	Aspect float64 `json:"aspect,omitempty"`
	Gap    float64 `json:"gap,omitempty"`
	// MP4 に変換するときの、かんたん設定。仕様: docs/spec/convert.md#かんたん設定既定の画面
	Codec   string `json:"codec,omitempty"`
	Quality string `json:"quality,omitempty"`
	HD720   bool   `json:"hd720,omitempty"`
}

// outFormats は、無劣化の書き出しの形式と、パケットの大きさ（0 は元のまま）・拡張子（"" は元のまま）。
// 仕様: docs/spec/cut-export.md
var outFormats = []struct {
	id, label, ext string
	psize          int
}{
	{"same", "fmt.same", "", 0},
	{"ts", "fmt.ts", ".ts", 188},
	{"m2ts", "fmt.m2ts", ".m2ts", 192},
	{"mts", "fmt.mts", ".mts", 192},
	{"mp4-remux", "fmt.mp4_remux", ".mp4", 0}, // 仕様: docs/spec/convert.md#使い方
	{"mp4", "fmt.mp4", ".mp4", 0},
}

type job struct {
	progress float64
	status   string
	done     bool
	err      error
	result   any
	cancel   context.CancelFunc
}

type bridge struct {
	mu     sync.Mutex
	ffmpeg string
	s      *editor.Session
	proj   *project.Project // 読み込み中のプロジェクト（loadProject から applyProject まで）
	jobs   map[int]*job
	nextID int
}

var br = &bridge{jobs: map[int]*job{}}

// call は、1 つの要求を処理して応答を返す。失敗したときは {"error": "…"}（いまの言語の文）。
func call(req []byte) []byte {
	var r request
	if err := json.Unmarshal(req, &r); err != nil {
		return reply(nil, err)
	}
	v, err := br.handle(r)
	return reply(v, err)
}

func reply(v any, err error) []byte {
	if err != nil {
		v = map[string]string{"error": err.Error()}
	}
	b, e := json.Marshal(v)
	if e != nil {
		b, _ = json.Marshal(map[string]string{"error": e.Error()})
	}
	return b
}

var errNoFile = errors.New("no file")

func (b *bridge) handle(r request) (any, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	switch r.Op {
	case "init":
		i18n.SetLang(r.Lang)
		b.ffmpeg = findFFmpeg(r.Bundle)
		return map[string]any{"ffmpeg": b.ffmpeg, "lang": i18n.Lang(), "formats": formatList()}, nil
	case "setLang":
		i18n.SetLang(r.Lang)
		return map[string]any{"lang": i18n.Lang(), "formats": formatList()}, nil
	case "strings":
		return i18n.Catalog(i18n.Lang()), nil
	case "open":
		return b.startOpen(r.Path), nil
	case "poll":
		return b.poll(r.ID)
	case "cancel":
		if j := b.jobs[r.ID]; j != nil && j.cancel != nil {
			j.cancel()
		}
		return map[string]any{}, nil
	case "close":
		b.s = nil
		return map[string]any{}, nil
	}
	// ここから先は、ファイルを開いているときだけ
	s := b.s
	if s == nil {
		return nil, errNoFile
	}
	switch r.Op {
	case "file":
		return b.fileInfo(), nil
	case "state":
	case "goTo":
		s.GoTo(r.Pos)
	case "step":
		s.GoTo(s.Cur + r.D)
	case "jumpKey":
		s.JumpKey(r.D)
	case "seek":
		s.GoTo(s.NearestPos(r.T))
	case "setIn":
		s.SetIn()
	case "setOut":
		s.SetOut()
	case "addSeg":
		if err := s.AddSeg(); err != nil {
			return nil, errors.New(i18n.T("msg.end_before_start"))
		}
	case "delSeg":
		s.DelSeg(r.Index)
	case "clearSegs":
		s.Segs = nil
	case "setMode":
		how := editor.ModeClear
		if r.Invert {
			how = editor.ModeInvert
		}
		s.SetMode(r.Remove, how)
	case "smart":
		if r.On {
			if reason := s.SmartReason(b.ffmpeg); reason != "" {
				return nil, errors.New(reason)
			}
			if s.Frames == nil {
				return b.startFrames(), nil // 読み終わったら、画面がもう一度 smart を送る
			}
		}
		s.SetSmart(r.On)
	case "preview":
		return b.preview(r.Pos, r.Width)
	case "loadCaptions":
		return b.startCaptions(), nil
	case "captionList":
		return b.captionList(r.Query), nil
	case "captionGo":
		s.GoToCaption(r.Index)
	case "captionStep": // ↑ / ↓ で前後の字幕へ。仕様: docs/spec/captions.md#字幕の一覧から移動
		s.StepCaption(r.D)
	case "playArgs": // 再生のための ffmpeg の引数。仕様: docs/spec/playback.md
		if b.ffmpeg == "" {
			return nil, errors.New(i18n.T("preview.no_ffmpeg"))
		}
		w, h := int(r.W)/2*2, int(r.H)/2*2
		return map[string]any{"ffmpeg": b.ffmpeg, "fps": editor.PlayFPS, "rate": editor.PlayAudioRate, "w": w, "h": h,
			"video": editor.PlayVideoArgs(s.Info.Path, r.T, w, h), "audio": editor.PlayAudioArgs(s.Info.Path, r.T)}, nil
	case "playAt": // 再生中の時刻 t の字幕（重ねる画面と、一覧で強調する番号）と、サムネイル一覧に並べる位置（現在位置は動かさない）
		// 仕様: docs/spec/playback.md#再生と停止
		// 仕様: docs/spec/captions.md#字幕の一覧から移動
		var screen *captions.CaptionScreen
		ci := captions.CaptionAt(s.Captions, r.T)
		if ci >= 0 {
			screen = s.Captions[ci].Screen
		}
		sl := s.PlayStrip(r.T)
		return map[string]any{"screen": screen, "caption": ci, "strip": sl.Pos, "after": sl.After, "t0": sl.T0, "t1": sl.T1}, nil
	case "stripLayout": // サムネイル一覧の大きさから、並べる数を決める。仕様: docs/spec/preview.md#サムネイル一覧
		s.Side = editor.StripSide(r.W, r.H, r.Aspect, r.Gap)
	case "plan":
		return b.plan(r)
	case "export":
		if editor.IsMP4(r.Format) {
			return b.startConvert(r)
		}
		return b.startExport(r)
	case "loadProject":
		return b.loadProject(r.Path)
	case "checkSource":
		return b.checkSource(r.Path)
	case "saveProject":
		return b.saveProject(r)
	case "applyProject":
		return b.applyProject()
	case "formatCheck":
		return b.formatCheck(r), nil
	case "estimate":
		return b.startEstimate(r)
	default:
		return nil, fmt.Errorf("unknown op %q", r.Op)
	}
	return b.state(), nil
}

func formatList() []map[string]string {
	var out []map[string]string
	for _, f := range outFormats {
		out = append(out, map[string]string{"id": f.id, "label": i18n.T(f.label)})
	}
	return out
}

// findFFmpeg は、.app に同梱した ffmpeg → PATH → Homebrew などの一般的な場所、の順に探す。
// Finder から起動したアプリは、シェルの PATH を引き継がないため、一般的な場所も見る。
// 仕様: docs/spec/preview.md#ffmpeg
func findFFmpeg(bundle string) string {
	var cands []string
	if bundle != "" {
		cands = append(cands, filepath.Join(bundle, "ffmpeg"))
	}
	if p, err := exec.LookPath("ffmpeg"); err == nil {
		cands = append(cands, p)
	}
	cands = append(cands, "/opt/homebrew/bin/ffmpeg", "/usr/local/bin/ffmpeg", "/opt/local/bin/ffmpeg")
	for _, c := range cands {
		if st, err := os.Stat(c); err == nil && !st.IsDir() && st.Mode()&0o111 != 0 {
			return c
		}
	}
	return ""
}

func (b *bridge) newJob() (int, *job, context.Context) {
	b.nextID++
	ctx, cancel := context.WithCancel(context.Background())
	j := &job{cancel: cancel}
	b.jobs[b.nextID] = j
	return b.nextID, j, ctx
}

func (b *bridge) update(fn func()) {
	b.mu.Lock()
	defer b.mu.Unlock()
	fn()
}

func (b *bridge) poll(id int) (any, error) {
	j := b.jobs[id]
	if j == nil {
		return nil, fmt.Errorf("unknown job %d", id)
	}
	out := map[string]any{"progress": j.progress, "status": j.status, "done": j.done}
	if j.done {
		delete(b.jobs, id)
		if j.err != nil {
			out["error"] = j.err.Error()
			out["cancelled"] = errors.Is(j.err, core.ErrCancel) || errors.Is(j.err, context.Canceled)
		} else {
			out["result"] = j.result
		}
	}
	return out, nil
}

func (b *bridge) startOpen(path string) any {
	id, j, ctx := b.newJob()
	b.s = nil
	j.status = i18n.T("info.scanning")
	go func() {
		info, err := core.Scan(path, func(p float64) { b.update(func() { j.progress = p }) }, func() bool { return ctx.Err() != nil })
		b.update(func() {
			j.done, j.err = true, err
			if err == nil {
				b.s = editor.New(info)
				j.result = b.fileInfo()
			}
		})
	}()
	return map[string]any{"job": id}
}

func (b *bridge) startFrames() any {
	id, j, _ := b.newJob()
	s := b.s
	j.status = i18n.T("smart.loading")
	go func() {
		fr, err := smartcut.LoadFrames(s.Info)
		b.update(func() {
			j.done, j.err = true, err
			if err == nil && b.s == s {
				s.Frames = fr
			}
		})
	}()
	return map[string]any{"job": id}
}

// fileInfo は、開いた録画の変わらない情報（タイムラインの目盛りなど）。
func (b *bridge) fileInfo() any {
	s := b.s
	var size int64
	if st, err := os.Stat(s.Info.Path); err == nil {
		size = st.Size()
	}
	keys := make([]float64, 0, len(s.Bounds))
	for _, k := range s.Bounds {
		keys = append(keys, k.T)
	}
	return map[string]any{
		"path":        s.Info.Path,
		"duration":    s.Info.Duration,
		"keyTimes":    keys,
		"info":        s.InfoText(size),
		"smartReason": s.SmartReason(b.ffmpeg),
		"psize":       s.Info.PSize,
		"state":       b.state(),
	}
}

type segOut struct {
	A, B   int
	TA, TB float64
	Text   string
}

// state は、編集の状態のうち、画面を描くのに要るもの。
func (b *bridge) state() any {
	s := b.s
	segs := []segOut{}
	for n, g := range s.Segs {
		segs = append(segs, segOut{g[0], g[1], s.PosT(g[0]), s.PosT(g[1]), s.SegText(n)})
	}
	ci, caption := s.CaptionIndex(), ""
	var screen *captions.CaptionScreen // テレビと同じに描くための配置。仕様: docs/spec/captions.md#プレビューに重ねる
	if ci >= 0 {
		caption, screen = s.Captions[ci].Text, s.Captions[ci].Screen
	}
	strip := s.StripPositions()
	stripT := make([]float64, len(strip))
	for i, p := range strip {
		if p >= 0 {
			stripT[i] = s.PosT(p)
		}
	}
	return map[string]any{
		"cur": s.Cur, "end": s.End(), "curT": s.PosT(s.Cur),
		"in": s.In, "out": s.Out, "inT": s.PosT(s.In), "outT": s.PosT(s.Out),
		"segs": segs, "remove": s.Remove, "smart": s.Smart && s.Frames != nil,
		"posText": s.PosText(), "selText": s.SelText(),
		"strip":   strip,
		"caption": caption, "captionIdx": ci, "captionsLoaded": s.CaptionsLoaded, "screen": screen,
	}
}

// startCaptions は、字幕を読む（ファイルを開いたあと、画面が頼む）。
// 仕様: docs/spec/captions.md#読み取る字幕
func (b *bridge) startCaptions() any {
	id, j, ctx := b.newJob()
	s := b.s
	go func() {
		cs, err := captions.ReadCaptions(s.Info, func() bool { return ctx.Err() != nil })
		b.update(func() {
			j.done, j.err = true, err
			if err == nil {
				s.Captions, s.CaptionsLoaded = cs, true
			}
		})
	}()
	return map[string]any{"job": id}
}

// captionList は、query を含む字幕の一覧。
// 仕様: docs/spec/captions.md#字幕の一覧から移動
func (b *bridge) captionList(q string) any {
	s := b.s
	items := []map[string]any{}
	for _, i := range s.FilterCaptions(q) {
		items = append(items, map[string]any{"i": i, "t": s.Captions[i].Start, "text": s.CaptionLine(i)})
	}
	return map[string]any{"items": items, "loaded": s.CaptionsLoaded}
}

// preview は、位置 pos の静止画を、幅 width の RGB（base64）で返す。
func (b *bridge) preview(pos, width int) (any, error) {
	s := b.s
	if b.ffmpeg == "" {
		return nil, errors.New(i18n.T("preview.no_ffmpeg"))
	}
	if pos < 0 || pos > s.End() {
		return nil, fmt.Errorf("position %d out of range", pos)
	}
	args := s.FrameArgs(pos, max(width, 64))
	ff := b.ffmpeg
	// ffmpeg を待つ間は、ほかの要求を止めない
	b.mu.Unlock()
	defer b.mu.Lock()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, ff, args...).Output()
	if err != nil {
		return nil, err
	}
	w, h, rgb, err := parsePPM(out)
	if err != nil {
		return nil, err
	}
	return map[string]any{"w": w, "h": h, "rgb": base64.StdEncoding.EncodeToString(rgb)}, nil
}

func parsePPM(d []byte) (w, h int, rgb []byte, err error) {
	var magic string
	var mx, n int
	if n, err = fmt.Sscan(string(d[:min(len(d), 64)]), &magic, &w, &h, &mx); err != nil || n != 4 || magic != "P6" || mx != 255 {
		return 0, 0, nil, fmt.Errorf("not a PPM image")
	}
	size := w * h * 3
	if len(d) < size {
		return 0, 0, nil, fmt.Errorf("short PPM image")
	}
	return w, h, d[len(d)-size:], nil
}

func formatOf(id string) (ext string, psize int) {
	for _, f := range outFormats {
		if f.id == id {
			return f.ext, f.psize
		}
	}
	return "", 0
}

// plan は、書き出す前の確認: 既定の保存先、書き出すファイル、すでにあるファイル。
// 仕様: docs/spec/gui.md#書き出し
func (b *bridge) plan(r request) (any, error) {
	s := b.s
	ranges := s.ExportRanges()
	if len(ranges) == 0 {
		key := "msg.nothing_to_export_hint"
		if s.Remove {
			key = "msg.nothing_to_export"
		}
		return nil, errors.New(i18n.T(key))
	}
	src := s.Info.Path
	ext, _ := formatOf(r.Format)
	if ext == "" {
		if ext = filepath.Ext(src); ext == "" {
			ext = ".ts"
		}
	}
	base := filepath.Base(src)
	base = base[:len(base)-len(filepath.Ext(base))]
	res := map[string]any{"initial": base + "_cut" + ext, "dir": filepath.Dir(src), "ext": ext}
	if r.Out != "" {
		var outs, exist []string
		for _, j := range editor.PlanJobs(r.Out, ranges, r.Join) {
			if sameFile(j.Out, src) {
				return nil, errors.New(i18n.T("msg.same_as_source"))
			}
			outs = append(outs, j.Out)
			if _, err := os.Stat(j.Out); err == nil && j.Out != r.Out { // 保存ダイアログで尋ね済みの名前は除く
				exist = append(exist, filepath.Base(j.Out))
			}
		}
		res["outs"], res["exist"] = outs, exist
	}
	return res, nil
}

func sameFile(a, b string) bool {
	sa, err1 := os.Stat(a)
	sb, err2 := os.Stat(b)
	return err1 == nil && err2 == nil && os.SameFile(sa, sb)
}

// startExport は、無劣化（スマートカットならフレーム単位）で書き出す。
// 仕様: docs/spec/cut-export.md
// 仕様: docs/spec/smart-cut.md#書き出しの結果
func (b *bridge) startExport(r request) (any, error) {
	s := b.s
	ranges := s.ExportRanges()
	if len(ranges) == 0 || r.Out == "" {
		return nil, errors.New(i18n.T("msg.nothing_to_export"))
	}
	_, psize := formatOf(r.Format)
	jobs := editor.PlanJobs(r.Out, ranges, r.Join)
	id, j, ctx := b.newJob()
	smart := s.Smart && s.Frames != nil
	info, fr, ff := s.Info, s.Frames, b.ffmpeg
	pkts := make([][][2]int64, len(jobs))
	if !smart {
		for i, jb := range jobs {
			pkts[i] = s.PktRanges(jb.Segs)
		}
	}
	go func() {
		var outs []string
		var err error
		for n, jb := range jobs {
			b.update(func() { j.status = i18n.T("status.exporting", n+1, len(jobs), filepath.Base(jb.Out)) })
			prog := func(p float64) { b.update(func() { j.progress = (float64(n) + p) / float64(len(jobs)) }) }
			if smart {
				_, err = smartcut.SmartExport(ctx, info, fr, jb.Segs, jb.Out, psize, smartcut.SmartOptions{FFmpeg: ff}, prog)
				if err != nil && ctx.Err() != nil {
					err = core.ErrCancel
				}
			} else {
				_, err = core.Export(info, pkts[n], jb.Out, psize, prog, func() bool { return ctx.Err() != nil })
			}
			if err != nil {
				break
			}
			outs = append(outs, jb.Out)
		}
		b.update(func() {
			j.done, j.err = true, err
			if err == nil {
				j.result = map[string]any{"outs": outs, "message": i18n.T("msg.export_done", joinLines(outs))}
			} else if !errors.Is(err, core.ErrCancel) {
				j.err = errors.New(i18n.T("msg.export_failed", err))
			}
		})
	}()
	return map[string]any{"job": id}, nil
}

func joinLines(ss []string) string {
	out := ""
	for i, s := range ss {
		if i > 0 {
			out += "\n"
		}
		out += s
	}
	return out
}
