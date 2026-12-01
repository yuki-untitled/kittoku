// Package cli は、画面を使わずに、まとめて・自動で切るためのコマンド（Mac・Linux の kittoku-cli と、Windows の kittoku.exe の CLI）。
package cli

// kittoku-cli: 画面を使わずに、まとめて・自動で切るためのコマンド。
// 仕様: docs/spec/cli.md

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/yuki-untitled/kittoku/core/captions"
	"github.com/yuki-untitled/kittoku/core/convert"
	"github.com/yuki-untitled/kittoku/core/project"
	"github.com/yuki-untitled/kittoku/core/smartcut"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/yuki-untitled/kittoku/core"
	"github.com/yuki-untitled/kittoku/i18n"
)

// 終了コード。仕様: docs/spec/cli.md#終了コード
const (
	exitOK       = 0
	exitError    = 1
	exitUsage    = 2
	exitCanceled = 130
)

// usageError は指定の誤り（終了コード 2）。
type usageError struct{ err error }

func (e usageError) Error() string { return e.err.Error() }
func (e usageError) Unwrap() error { return e.err }

func usage(key string, args ...any) error { return usageError{i18n.Err(key, args...)} }

// opts はコマンドラインの指定。
type opts struct {
	cmd     string
	files   []string
	output  string
	ranges  []string
	format  string
	project string
	lang    string
	codec   string
	quality string
	set     map[string]bool // 書かれた指定（--join をプロジェクトより優先するかの判断などに使う）
}

var valueFlags = map[string]bool{"-o": true, "--range": true, "--format": true, "--project": true, "--lang": true,
	"--codec": true, "--quality": true}

// 各コマンドで使える指定。仕様: docs/spec/cli.md#コマンド
var allowed = map[string]map[string]bool{
	"info":     {"--keyframes": true, "--json": true, "--lang": true, "--quiet": true},
	"captions": {"-o": true, "--overwrite": true, "--lang": true, "--quiet": true},
	"convert": {"-o": true, "--range": true, "--remove": true, "--join": true, "--remux": true, "--codec": true,
		"--quality": true, "--720p": true, "--overwrite": true, "--json": true, "--lang": true, "--quiet": true},
	"cut": {"-o": true, "--range": true, "--remove": true, "--join": true, "--format": true, "--project": true, "--smart": true,
		"--force": true, "--overwrite": true, "--json": true, "--lang": true, "--quiet": true},
}

// parse は、コマンドの後ろの FILE と指定を、どの順番で書かれていても読む。
func parse(args []string) (*opts, error) {
	o := &opts{set: map[string]bool{}}
	if len(args) == 0 {
		return nil, usage("cli.err.unknown_command", "")
	}
	o.cmd = args[0]
	ok, known := allowed[o.cmd]
	if !known {
		return nil, usage("cli.err.unknown_command", o.cmd)
	}
	for i := 1; i < len(args); i++ {
		a := args[i]
		if !strings.HasPrefix(a, "-") || a == "-" {
			o.files = append(o.files, a)
			continue
		}
		name, val, hasVal := strings.Cut(a, "=")
		if !ok[name] {
			return nil, usage("cli.err.unknown_option", name)
		}
		o.set[name] = true
		if !valueFlags[name] {
			if hasVal {
				return nil, usage("cli.err.unknown_option", a)
			}
			continue
		}
		if !hasVal {
			if i+1 >= len(args) {
				return nil, usage("cli.err.missing_value", name)
			}
			i++
			val = args[i]
		}
		switch name {
		case "-o":
			o.output = val
		case "--range":
			o.ranges = append(o.ranges, val)
		case "--format":
			o.format = val
		case "--project":
			o.project = val
		case "--lang":
			o.lang = val
		case "--codec":
			o.codec = val
		case "--quality":
			o.quality = val
		}
	}
	return o, nil
}

// langArg は、指定の誤りより先に言語を決めるため、--lang だけを先に拾う。
func langArg(args []string) string {
	for i, a := range args {
		if a == "--lang" && i+1 < len(args) {
			return args[i+1]
		}
		if v, ok := strings.CutPrefix(a, "--lang="); ok {
			return v
		}
	}
	return ""
}

// Prog は、使い方の説明に出すコマンドの名前（Windows では kittoku.exe 自身が CLI になるので "kittoku"）。
var Prog = "kittoku-cli"

// IsCommand は、arg が CLI のコマンド（またはヘルプ）か。Windows の kittoku.exe が、画面と CLI のどちらで動くかを決めるのに使う。
// 仕様: docs/spec/cli.md
func IsCommand(arg string) bool {
	switch arg {
	case "info", "cut", "convert", "captions", "help", "--help", "-h":
		return true
	}
	return false
}

// usageText は、使い方の説明（コマンドの名前を Prog に合わせる）。
func usageText() string { return strings.ReplaceAll(i18n.T("cli.usage"), "kittoku-cli", Prog) }

// Run は、CLI を 1 回動かし、終了コードを返す。仕様: docs/spec/cli.md#終了コード
func Run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	i18n.SetLang(i18n.DetectOS())
	if l := langArg(args); l != "" && !i18n.SetLang(l) {
		fmt.Fprintln(stderr, i18n.T("cli.error", i18n.T("cli.err.bad_lang", l)))
		return exitUsage
	}
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" || args[0] == "-h" {
		w, code := stdout, exitOK
		if len(args) == 0 {
			w, code = stderr, exitUsage
		}
		fmt.Fprintln(w, usageText())
		return code
	}
	o, err := parse(args)
	if err == nil {
		c := &cli{ctx: ctx, o: o, stdout: stdout, stderr: stderr, showProgress: !o.set["--quiet"] && isTerminal(stderr)}
		switch o.cmd {
		case "info":
			err = c.info()
		case "cut":
			err = c.cut()
		case "convert":
			err = c.convert()
		case "captions":
			err = c.captions()
		}
	}
	switch {
	case err == nil:
		return exitOK
	case errors.Is(err, core.ErrCancel):
		fmt.Fprintln(stderr, i18n.T("cli.cancelled"))
		return exitCanceled
	}
	fmt.Fprintln(stderr, i18n.T("cli.error", err))
	var ue usageError
	if errors.As(err, &ue) {
		fmt.Fprintln(stderr, "\n"+usageText())
		return exitUsage
	}
	return exitError
}

type cli struct {
	ctx            context.Context
	o              *opts
	stdout, stderr io.Writer
	showProgress   bool // 端末に出すときだけ進捗を出す（ログに残すと行がつながって読めないため）
}

func isTerminal(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	st, err := f.Stat()
	return err == nil && st.Mode()&os.ModeCharDevice != 0
}

func (c *cli) canceled() bool { return c.ctx.Err() != nil }

// progress は進捗を標準エラー出力の 1 行に上書きで出す。--quiet なら何もしない。
func (c *cli) progress(key string, args ...any) func(float64) {
	if !c.showProgress {
		return nil
	}
	last := -1
	return func(p float64) {
		if v := int(p * 100); v != last {
			last = v
			fmt.Fprintf(c.stderr, "\r%s", i18n.T(key, append(args, v)...))
		}
	}
}

func (c *cli) endProgress() {
	if c.showProgress {
		fmt.Fprintln(c.stderr)
	}
}

func (c *cli) scan(path string) (*core.TSInfo, error) {
	info, err := core.Scan(path, c.progress("cli.progress.scan"), c.canceled)
	c.endProgress()
	return info, err
}

func (c *cli) oneFile() (string, error) {
	switch len(c.o.files) {
	case 0:
		return "", usage("cli.err.missing_file")
	case 1:
		return c.o.files[0], nil
	}
	return "", usage("cli.err.too_many_files", strings.Join(c.o.files, " "))
}

// info: 形式・コーデック・長さ・キーフレーム数を表示する。
// 仕様: docs/spec/cli.md#コマンド
func (c *cli) info() error {
	path, err := c.oneFile()
	if err != nil {
		return err
	}
	info, err := c.scan(path)
	if err != nil {
		return err
	}
	fm := "TS (188)"
	if info.PSize == 192 {
		fm = "M2TS (192)"
	}
	if c.o.set["--json"] {
		type kf struct {
			Time   float64 `json:"time"`
			Packet int64   `json:"packet"`
		}
		out := struct {
			Path          string  `json:"path"`
			PacketSize    int     `json:"packet_size"`
			Codec         string  `json:"codec"`
			VideoPID      int     `json:"video_pid"`
			Duration      float64 `json:"duration"`
			KeyframeCount int     `json:"keyframe_count"`
			Keyframes     []kf    `json:"keyframes,omitempty"`
		}{path, info.PSize, info.CodecName(), int(info.VideoPID), info.Duration, len(info.Keyframes), nil}
		if c.o.set["--keyframes"] {
			out.Keyframes = []kf{}
			for _, k := range info.Keyframes {
				out.Keyframes = append(out.Keyframes, kf{k.T, k.Pkt})
			}
		}
		return writeJSON(c.stdout, out)
	}
	fmt.Fprintln(c.stdout, i18n.T("cli.info.file", path))
	fmt.Fprintln(c.stdout, i18n.T("cli.info.format", fm))
	fmt.Fprintln(c.stdout, i18n.T("cli.info.video", info.CodecName(), fmt.Sprintf("%X", info.VideoPID)))
	fmt.Fprintln(c.stdout, i18n.T("cli.info.duration", core.FmtTime(info.Duration)))
	fmt.Fprintln(c.stdout, i18n.T("cli.info.keyframes", len(info.Keyframes)))
	if c.o.set["--keyframes"] {
		for n, k := range info.Keyframes {
			fmt.Fprintf(c.stdout, "%d\t%s\t%d\n", n+1, core.FmtTime(k.T), k.Pkt)
		}
	}
	return nil
}

func writeJSON(w io.Writer, v any) error {
	e := json.NewEncoder(w)
	e.SetIndent("", "  ")
	return e.Encode(v)
}

// outFormat は出力形式の名前から、書き出すパケットの大きさを返す（0 は元と同じ）。
func outFormat(name string) (int, error) {
	switch name {
	case "", "same":
		return 0, nil
	case "ts":
		return 188, nil
	case "m2ts", "mts":
		return 192, nil
	}
	return 0, usage("cli.err.bad_format", name)
}

// parseRange は "開始-終了" を秒の組に直す。
func parseRange(s string) ([2]float64, error) {
	a, b, ok := strings.Cut(s, "-")
	if ok {
		t0, e0 := project.ParseTime(a)
		t1, e1 := project.ParseTime(b)
		if e0 == nil && e1 == nil && t1 > t0 {
			return [2]float64{t0, t1}, nil
		}
	}
	return [2]float64{}, usage("cli.err.bad_range", s)
}

// cut: 区間を切り出す。
// 仕様: docs/spec/cli.md#cut-の指定
func (c *cli) cut() error {
	o := c.o
	if o.project != "" && (len(o.ranges) > 0 || o.set["--remove"]) {
		return usage("cli.err.project_conflict")
	}
	if o.project == "" && len(o.ranges) == 0 {
		return usage("cli.err.no_range")
	}
	if o.output == "" {
		return usage("cli.err.missing_output")
	}
	format, join := o.format, o.set["--join"]
	var times [][2]float64
	for _, r := range o.ranges {
		t, err := parseRange(r)
		if err != nil {
			return err
		}
		times = append(times, t)
	}

	var proj *project.Project
	var src string
	if o.project != "" {
		if len(o.files) > 1 {
			return usage("cli.err.too_many_files", strings.Join(o.files, " "))
		}
		var err error
		if proj, err = project.LoadProject(o.project); err != nil {
			return err
		}
		if len(o.files) == 1 {
			src = o.files[0]
		} else if src = proj.FindSource(o.project); src == "" {
			return i18n.Err("cli.err.source_not_found", proj.Source.AbsPath)
		}
		same, err := proj.SourceMatches(src)
		if err != nil {
			return err
		}
		if !same {
			if !o.set["--force"] {
				return i18n.Err("cli.err.source_differs")
			}
			fmt.Fprintln(c.stderr, i18n.T("cli.warning", i18n.T("cli.warn.source_differs")))
		}
		if !o.set["--format"] {
			format = proj.Output.Format
		}
		if !o.set["--join"] {
			join = proj.Output.Join
		}
	} else {
		var err error
		if src, err = c.oneFile(); err != nil {
			return err
		}
	}
	psize, err := outFormat(format)
	if err != nil {
		return err
	}

	info, err := c.scan(src)
	if err != nil {
		return err
	}
	b := info.Boundaries()
	// スマートカットで保存したプロジェクトは、--smart が無くてもフレーム単位で切る。仕様: docs/spec/project-file.md#保存する内容
	if o.set["--smart"] || proj != nil && proj.Smart {
		return c.smartCut(info, src, proj, times, psize, join)
	}
	var ranges [][2]int64
	switch {
	case proj != nil:
		// GUI と同じ区間（キーフレーム境界）をそのまま使う。仕様: docs/spec/project-file.md#受入基準
		idx := proj.BoundaryRanges(b)
		if proj.Mode == project.ModeRemove {
			idx = core.Complement(idx, 0, len(b)-1)
		}
		for _, r := range idx {
			ranges = append(ranges, [2]int64{b[r[0]].Pkt, b[r[1]].Pkt})
		}
	case o.set["--remove"]:
		// 残る部分を外側のキーフレームに広げる（消す区間は内側に縮む）。仕様: docs/spec/cli.md#cut-の指定
		var keep [][2]int64
		for _, t := range core.Complement(times, 0, info.Duration) {
			s, e := core.SnapRange(info, t[0], t[1])
			keep = append(keep, [2]int64{s, e})
		}
		ranges = core.MergeRanges(keep)
	default:
		for _, t := range times {
			s, e := core.SnapRange(info, t[0], t[1])
			if e > s {
				ranges = append(ranges, [2]int64{s, e})
			}
		}
	}
	if len(ranges) == 0 {
		return i18n.Err("err.nothing_to_export")
	}

	outs, err := c.outputs(src, len(ranges), join)
	if err != nil {
		return err
	}
	var results []cutResult
	for n, out := range outs {
		segs := ranges
		if len(outs) > 1 {
			segs = ranges[n : n+1]
		}
		size, err := core.Export(info, segs, out, psize,
			c.progress("cli.progress.export", n+1, len(outs), filepath.Base(out)), c.canceled)
		c.endProgress()
		if err != nil {
			return err
		}
		results = append(results, cutResult{Path: out, Bytes: size})
		c.done(out)
	}
	return c.report(results)
}

type cutResult struct {
	Path    string `json:"path"`
	Bytes   int64  `json:"bytes"`
	Rebuilt *int   `json:"rebuilt_frames,omitempty"` // スマートカットで作り直した絵の数
}

// captions: 字幕を SRT 形式で書き出す（-o が無ければ標準出力）。
// 仕様: docs/spec/cli.md#captions-の指定
// 仕様: docs/spec/captions.md#コマンドライン
func (c *cli) captions() error {
	path, err := c.oneFile()
	if err != nil {
		return err
	}
	if c.o.output != "" {
		if sameFile(c.o.output, path) {
			return i18n.Err("cli.err.same_as_source", c.o.output)
		}
		if _, err := os.Stat(c.o.output); err == nil && !c.o.set["--overwrite"] {
			return i18n.Err("cli.err.exists", c.o.output)
		}
	}
	info, err := c.scan(path)
	if err != nil {
		return err
	}
	cs, err := captions.ReadCaptions(info, c.canceled)
	if err != nil {
		return err
	}
	if len(cs) == 0 {
		fmt.Fprintln(c.stderr, i18n.T("captions.none"))
		return nil
	}
	if c.o.output == "" {
		return captions.WriteSRT(c.stdout, cs)
	}
	f, err := os.Create(c.o.output)
	if err != nil {
		return err
	}
	if err := captions.WriteSRT(f, cs); err != nil {
		f.Close()
		os.Remove(c.o.output)
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	c.done(c.o.output)
	return nil
}

// outputs は、n 個の区間を書き出すファイル名を決め、書き始める前にすべての出力先を確かめる
// （途中で止まって一部だけできるのを避ける）。
func (c *cli) outputs(src string, n int, join bool) ([]string, error) {
	var outs []string
	if join || n == 1 {
		outs = []string{c.o.output}
	} else {
		ext := filepath.Ext(c.o.output)
		stem := strings.TrimSuffix(c.o.output, ext)
		for i := 0; i < n; i++ {
			outs = append(outs, fmt.Sprintf("%s_%03d%s", stem, i+1, ext))
		}
	}
	for _, out := range outs {
		if sameFile(out, src) {
			return nil, i18n.Err("cli.err.same_as_source", out)
		}
		if _, err := os.Stat(out); err == nil && !c.o.set["--overwrite"] {
			return nil, i18n.Err("cli.err.exists", out)
		}
	}
	return outs, nil
}

func (c *cli) done(out string) {
	if !c.o.set["--json"] && !c.o.set["--quiet"] {
		fmt.Fprintln(c.stderr, i18n.T("cli.done", out))
	}
}

func (c *cli) report(results []cutResult) error {
	if c.o.set["--json"] {
		return writeJSON(c.stdout, struct {
			Outputs []cutResult `json:"outputs"`
		}{results})
	}
	return nil
}

// smartCut は、フレーム単位で切る（端だけ作り直す）。時刻は最も近いフレームに合わせる。
// 仕様: docs/spec/cli.md#cut-の指定
// 仕様: docs/spec/smart-cut.md
func (c *cli) smartCut(info *core.TSInfo, src string, proj *project.Project, times [][2]float64, psize int, join bool) error {
	ff := core.FindFFmpeg()
	if ff == "" {
		return i18n.Err("err.no_ffmpeg_smart")
	}
	fr, err := smartcut.LoadFrames(info)
	if err != nil {
		return err
	}
	toFrames := func(ts [][2]float64) [][2]int {
		var out [][2]int
		for _, t := range ts {
			if s, e := fr.Nearest(t[0]), fr.Nearest(t[1]); e > s {
				out = append(out, [2]int{s, e})
			}
		}
		return out
	}
	var segs [][2]int
	switch {
	case proj != nil && proj.Smart:
		segs = proj.FrameRanges(fr)
		if proj.Mode == project.ModeRemove {
			segs = core.Complement(segs, 0, fr.Len())
		}
	case proj != nil:
		b := info.Boundaries()
		var ts [][2]float64
		for _, r := range proj.BoundaryRanges(b) {
			ts = append(ts, [2]float64{b[r[0]].T, b[r[1]].T})
		}
		segs = toFrames(ts)
		if proj.Mode == project.ModeRemove {
			segs = core.Complement(segs, 0, fr.Len())
		}
	case c.o.set["--remove"]:
		segs = core.Complement(toFrames(times), 0, fr.Len())
	default:
		segs = toFrames(times)
	}
	if len(segs) == 0 {
		return i18n.Err("err.nothing_to_export")
	}
	outs, err := c.outputs(src, len(segs), join)
	if err != nil {
		return err
	}
	var results []cutResult
	for n, out := range outs {
		ss := segs
		if len(outs) > 1 {
			ss = segs[n : n+1]
		}
		res, err := smartcut.SmartExport(c.ctx, info, fr, ss, out, psize, smartcut.SmartOptions{FFmpeg: ff},
			c.progress("cli.progress.export", n+1, len(outs), filepath.Base(out)))
		c.endProgress()
		if err != nil {
			return err
		}
		var size int64
		if st, err := os.Stat(out); err == nil {
			size = st.Size()
		}
		rebuilt := res.Rebuilt
		results = append(results, cutResult{Path: out, Bytes: size, Rebuilt: &rebuilt})
		c.done(out)
		if !c.o.set["--json"] && !c.o.set["--quiet"] {
			fmt.Fprintln(c.stderr, i18n.T("cli.info.smart", res.Rebuilt))
		}
	}
	return c.report(results)
}

func sameFile(a, b string) bool {
	x, e1 := os.Stat(a)
	y, e2 := os.Stat(b)
	return e1 == nil && e2 == nil && os.SameFile(x, y)
}

// convert: MP4 への入れ替え・変換（かんたん設定）。区間を書かなければ全体。
// 仕様: docs/spec/cli.md#convert-の指定
// 仕様: docs/spec/convert.md
func (c *cli) convert() error {
	o := c.o
	if o.output == "" {
		return usage("cli.err.missing_output")
	}
	opt := convert.ConvertOptions{Remux: o.set["--remux"], Codec: o.codec, Quality: o.quality, HD720: o.set["--720p"]}
	if opt.Codec == "" {
		opt.Codec = "h264"
	}
	if opt.Quality == "" {
		opt.Quality = "standard"
	}
	switch opt.Codec {
	case "h264", "hevc", "av1":
	default:
		return usage("cli.err.bad_codec", opt.Codec)
	}
	switch opt.Quality {
	case "high", "standard", "small":
	default:
		return usage("cli.err.bad_quality", opt.Quality)
	}
	var times [][2]float64
	for _, r := range o.ranges {
		t, err := parseRange(r)
		if err != nil {
			return err
		}
		times = append(times, t)
	}
	src, err := c.oneFile()
	if err != nil {
		return err
	}
	if opt.FFmpeg = core.FindFFmpeg(); opt.FFmpeg == "" {
		return i18n.Err("err.no_ffmpeg_convert")
	}
	info, err := c.scan(src)
	if err != nil {
		return err
	}
	if opt.Remux {
		if err := convert.CanRemux(info); err != nil {
			return err
		}
	}
	var ranges []core.TimeRange
	switch {
	case len(times) == 0:
		ranges = []core.TimeRange{{Start: 0, End: info.Duration}}
	case o.set["--remove"]:
		for _, t := range core.Complement(times, 0, info.Duration) {
			ranges = append(ranges, core.TimeRange{Start: t[0], End: t[1]})
		}
	default:
		for _, t := range times {
			ranges = append(ranges, core.TimeRange{Start: t[0], End: min(t[1], info.Duration)})
		}
	}
	if len(ranges) == 0 {
		return i18n.Err("err.nothing_to_export")
	}
	// 字幕・データ放送は MP4 に入らない。CLI では確かめずに、警告だけ出して続ける
	if si, err := convert.ProbeSource(c.ctx, opt.FFmpeg, src); err == nil && si.LosesData() {
		fmt.Fprintln(c.stderr, i18n.T("cli.warning", i18n.T("msg.loses_data")))
	}
	outs, err := c.outputs(src, len(ranges), o.set["--join"])
	if err != nil {
		return err
	}
	var results []cutResult
	for n, out := range outs {
		rs := ranges
		if len(outs) > 1 {
			rs = ranges[n : n+1]
		}
		res, err := convert.Convert(c.ctx, info, rs, out, opt, c.progress("cli.progress.export", n+1, len(outs), filepath.Base(out)))
		c.endProgress()
		if err != nil {
			return err
		}
		if res.Gaiji > 0 { // 仕様: docs/spec/captions.md#mp4-に字幕を残す
			fmt.Fprintln(c.stderr, i18n.T("cli.warning", i18n.T("msg.captions_gaiji", res.Gaiji)))
		}
		var size int64
		if st, err := os.Stat(out); err == nil {
			size = st.Size()
		}
		results = append(results, cutResult{Path: out, Bytes: size})
		c.done(out)
	}
	return c.report(results)
}
