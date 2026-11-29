package main

// kittoku-cli: 画面を使わずに、まとめて・自動で切るためのコマンド。
// 仕様: docs/spec/cli.md

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
	set     map[string]bool // 書かれた指定（--join をプロジェクトより優先するかの判断などに使う）
}

var valueFlags = map[string]bool{"-o": true, "--range": true, "--format": true, "--project": true, "--lang": true}

// 各コマンドで使える指定。仕様: docs/spec/cli.md#コマンド
var allowed = map[string]map[string]bool{
	"info": {"--keyframes": true, "--json": true, "--lang": true, "--quiet": true},
	"cut": {"-o": true, "--range": true, "--remove": true, "--join": true, "--format": true, "--project": true,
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

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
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
		fmt.Fprintln(w, i18n.T("cli.usage"))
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
		fmt.Fprintln(stderr, "\n"+i18n.T("cli.usage"))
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
		t0, e0 := core.ParseTime(a)
		t1, e1 := core.ParseTime(b)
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

	var proj *core.Project
	var src string
	if o.project != "" {
		if len(o.files) > 1 {
			return usage("cli.err.too_many_files", strings.Join(o.files, " "))
		}
		var err error
		if proj, err = core.LoadProject(o.project); err != nil {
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
	var ranges [][2]int64
	switch {
	case proj != nil:
		// GUI と同じ区間（キーフレーム境界）をそのまま使う。仕様: docs/spec/project-file.md#受入基準
		idx := proj.BoundaryRanges(b)
		if proj.Mode == core.ModeRemove {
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

	type job struct {
		out  string
		segs [][2]int64
	}
	var jobs []job
	if join || len(ranges) == 1 {
		jobs = []job{{o.output, ranges}}
	} else {
		ext := filepath.Ext(o.output)
		stem := strings.TrimSuffix(o.output, ext)
		for i, r := range ranges {
			jobs = append(jobs, job{fmt.Sprintf("%s_%03d%s", stem, i+1, ext), [][2]int64{r}})
		}
	}
	// 書き始める前に、すべての出力先を確かめる（途中で止まって一部だけできるのを避ける）
	for _, j := range jobs {
		if sameFile(j.out, src) {
			return i18n.Err("cli.err.same_as_source", j.out)
		}
		if _, err := os.Stat(j.out); err == nil && !o.set["--overwrite"] {
			return i18n.Err("cli.err.exists", j.out)
		}
	}

	type result struct {
		Path  string `json:"path"`
		Bytes int64  `json:"bytes"`
	}
	var results []result
	for n, j := range jobs {
		size, err := core.Export(info, j.segs, j.out, psize,
			c.progress("cli.progress.export", n+1, len(jobs), filepath.Base(j.out)), c.canceled)
		c.endProgress()
		if err != nil {
			return err
		}
		results = append(results, result{j.out, size})
		if !o.set["--json"] && !o.set["--quiet"] {
			fmt.Fprintln(c.stderr, i18n.T("cli.done", j.out))
		}
	}
	if o.set["--json"] {
		return writeJSON(c.stdout, struct {
			Outputs []result `json:"outputs"`
		}{results})
	}
	return nil
}

func sameFile(a, b string) bool {
	x, e1 := os.Stat(a)
	y, e2 := os.Stat(b)
	return e1 == nil && e2 == nil && os.SameFile(x, y)
}
