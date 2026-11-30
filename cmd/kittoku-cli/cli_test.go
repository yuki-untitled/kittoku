package main

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/yuki-untitled/kittoku/core/project"
	"github.com/yuki-untitled/kittoku/core/smartcut"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/yuki-untitled/kittoku/core"
	"github.com/yuki-untitled/kittoku/i18n"
)

// 仕様: docs/spec/cli.md#受入基準

var (
	srcOnce sync.Once
	srcPath string
	srcErr  string
)

// testSource は、0.5 秒ごとにキーフレームがある 10 秒の MPEG-2 TS を作る。
func testSource(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		if os.Getenv("KITTOKU_REQUIRE_FFMPEG") == "1" {
			t.Fatal("ffmpeg が見つかりません（KITTOKU_REQUIRE_FFMPEG=1）")
		}
		t.Skip("ffmpeg が無いため skip")
	}
	srcOnce.Do(func() {
		dir, err := os.MkdirTemp("", "kittoku-cli-test-")
		if err != nil {
			srcErr = err.Error()
			return
		}
		p := filepath.Join(dir, "rec.ts")
		out, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "testsrc2=size=320x240:rate=30",
			"-f", "lavfi", "-i", "sine=f=440:sample_rate=48000", "-t", "10",
			"-c:v", "mpeg2video", "-g", "15", "-b:v", "1M", "-c:a", "mp2", "-f", "mpegts", p).CombinedOutput()
		if err != nil {
			srcErr = err.Error() + string(out)
			return
		}
		srcPath = p
	})
	if srcPath == "" {
		t.Fatalf("テスト用 TS を作れない: %s", srcErr)
	}
	return srcPath
}

func TestMain(m *testing.M) {
	code := m.Run()
	if srcPath != "" {
		os.RemoveAll(filepath.Dir(srcPath))
	}
	os.Exit(code)
}

type result struct {
	code           int
	stdout, stderr string
}

func runCLI(t *testing.T, ctx context.Context, args ...string) result {
	t.Helper()
	if ctx == nil {
		ctx = context.Background()
	}
	var o, e bytes.Buffer
	code := run(ctx, append(args, "--lang", "ja"), &o, &e)
	return result{code, o.String(), e.String()}
}

func mustRead(t *testing.T, p string) []byte {
	t.Helper()
	d, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestInfo(t *testing.T) {
	// 受入基準 1: 形式・コーデック・長さ・キーフレーム数が出て、終了コード 0
	src := testSource(t)
	r := runCLI(t, nil, "info", src)
	if r.code != 0 {
		t.Fatalf("終了コード %d: %s", r.code, r.stderr)
	}
	for _, want := range []string{"形式: TS (188)", "映像: MPEG-2", "長さ: 0:00:", "キーフレーム: "} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("%q が無い:\n%s", want, r.stdout)
		}
	}
}

func TestInfoJSON(t *testing.T) {
	// 受入基準 9: info --json は JSON として読める
	src := testSource(t)
	r := runCLI(t, nil, "info", src, "--json", "--keyframes")
	var v struct {
		Codec         string `json:"codec"`
		KeyframeCount int    `json:"keyframe_count"`
		Keyframes     []any  `json:"keyframes"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &v); err != nil {
		t.Fatalf("JSON として読めない: %v\n%s", err, r.stdout)
	}
	if v.Codec != "MPEG-2" || v.KeyframeCount < 10 || len(v.Keyframes) != v.KeyframeCount {
		t.Errorf("中身が違う: %+v", v)
	}
}

func TestCutJoinAndSeparate(t *testing.T) {
	// 受入基準 2・3: --join で 1 ファイル、外すと _001 _002 の連番
	src := testSource(t)
	dir := t.TempDir()
	out := filepath.Join(dir, "out.ts")
	if r := runCLI(t, nil, "cut", src, "-o", out, "--range", "1-2", "--range", "5-6", "--join"); r.code != 0 {
		t.Fatalf("終了コード %d: %s", r.code, r.stderr)
	}
	if _, err := os.Stat(out); err != nil {
		t.Fatal("結合したファイルが無い")
	}
	if r := runCLI(t, nil, "cut", "-o", out, "--range", "1-2", src, "--range", "5-6"); r.code != 0 { // 指定の順番は自由
		t.Fatalf("終了コード %d: %s", r.code, r.stderr)
	}
	for _, n := range []string{"out_001.ts", "out_002.ts"} {
		if _, err := os.Stat(filepath.Join(dir, n)); err != nil {
			t.Errorf("%s が無い", n)
		}
	}
	a, b := mustRead(t, filepath.Join(dir, "out_001.ts")), mustRead(t, filepath.Join(dir, "out_002.ts"))
	if j := mustRead(t, out); len(j) < len(a)+len(b)-2*188*8 || len(j) > len(a)+len(b) {
		t.Errorf("結合した大きさ %d が、2 ファイルの合計 %d と合わない", len(j), len(a)+len(b))
	}
}

func TestCutTimeNotation(t *testing.T) {
	// 受入基準 4: 0:00:01-0:00:02 と 1-2 は同じ内容
	src := testSource(t)
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a.ts"), filepath.Join(dir, "b.ts")
	runCLI(t, nil, "cut", src, "-o", a, "--range", "0:00:01-0:00:02.000")
	runCLI(t, nil, "cut", src, "-o", b, "--range", "1-2")
	if !bytes.Equal(mustRead(t, a), mustRead(t, b)) {
		t.Error("時刻の書き方で中身が変わった")
	}
}

func TestCutSameAsGUI(t *testing.T) {
	// 受入基準 5: GUI と同じ区間（キーフレーム境界）なら 1 バイトも違わない
	src := testSource(t)
	info, err := core.Scan(src, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	b := info.Boundaries()
	dir := t.TempDir()
	gui := filepath.Join(dir, "gui.ts")
	if _, err := core.Export(info, [][2]int64{{b[4].Pkt, b[9].Pkt}}, gui, 0, nil, nil); err != nil {
		t.Fatal(err)
	}
	cli := filepath.Join(dir, "cli.ts")
	rng := core.FmtTime(b[4].T) + "-" + core.FmtTime(b[9].T)
	if r := runCLI(t, nil, "cut", src, "-o", cli, "--range", rng); r.code != 0 {
		t.Fatalf("終了コード %d: %s", r.code, r.stderr)
	}
	if !bytes.Equal(mustRead(t, gui), mustRead(t, cli)) {
		t.Error("GUI と CLI で中身が違う")
	}
}

func TestCutNoOverwrite(t *testing.T) {
	// 受入基準 6: 出力先があれば終了コード 1 で止まり、既存のファイルは変わらない
	src := testSource(t)
	out := filepath.Join(t.TempDir(), "out.ts")
	os.WriteFile(out, []byte("そのまま"), 0o644)
	if r := runCLI(t, nil, "cut", src, "-o", out, "--range", "1-2"); r.code != 1 {
		t.Errorf("終了コード %d、期待 1", r.code)
	}
	if string(mustRead(t, out)) != "そのまま" {
		t.Error("既存のファイルが変わった")
	}
	if r := runCLI(t, nil, "cut", src, "-o", out, "--range", "1-2", "--overwrite"); r.code != 0 {
		t.Errorf("--overwrite で終了コード %d", r.code)
	}
}

func TestUsageErrors(t *testing.T) {
	// 受入基準 7: 指定の誤りは終了コード 2。時刻の誤りはそれと分かるメッセージ
	src := testSource(t)
	r := runCLI(t, nil, "cut", src, "-o", "x.ts", "--range", "abc")
	if r.code != 2 || !strings.Contains(r.stderr, "区間の書き方が正しくありません") {
		t.Errorf("終了コード %d: %s", r.code, r.stderr)
	}
	for _, args := range [][]string{
		{"nosuch"}, {"info", src, "--bogus"}, {"cut", src, "--range", "1-2"}, {"cut", src, "-o", "x.ts", "--range", "3-1"},
		{"cut", src, "-o", "x.ts", "--range", "1-2", "--format", "mp4"}, {"info"},
		{"cut", src, "-o", "x.ts", "--project", "p.ktk", "--range", "1-2"},
	} {
		if r := runCLI(t, nil, args...); r.code != 2 {
			t.Errorf("%v: 終了コード %d、期待 2", args, r.code)
		}
	}
	if r := runCLI(t, nil, "info", filepath.Join(t.TempDir(), "none.ts")); r.code != 1 {
		t.Errorf("無いファイルで終了コード %d、期待 1", r.code)
	}
}

func TestCancel(t *testing.T) {
	// 受入基準 8: 中止すると終了コード 130 で、.part が残らない
	src := testSource(t)
	out := filepath.Join(t.TempDir(), "out.ts")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if r := runCLI(t, ctx, "cut", src, "-o", out, "--range", "1-8"); r.code != 130 {
		t.Errorf("終了コード %d、期待 130", r.code)
	}
	if m, _ := filepath.Glob(filepath.Join(filepath.Dir(out), "*")); len(m) != 0 {
		t.Errorf("ファイルが残った: %v", m)
	}
}

func TestLangEnglish(t *testing.T) {
	// i18n.md 受入基準 7: --lang en で TS でないファイルの info はエラーが英語
	p := filepath.Join(t.TempDir(), "not.ts")
	os.WriteFile(p, bytes.Repeat([]byte("not a transport stream "), 1000), 0o644)
	var o, e bytes.Buffer
	code := run(context.Background(), []string{"info", p, "--lang", "en"}, &o, &e)
	if code != 1 || !strings.Contains(e.String(), "Not recognized as MPEG-TS") {
		t.Errorf("終了コード %d: %s", code, e.String())
	}
	if code := run(context.Background(), []string{"info", p, "--lang", "fr"}, &o, &e); code != 2 {
		t.Errorf("--lang fr で終了コード %d、期待 2", code)
	}
	i18n.SetLang("ja")
}

func TestRemoveKeepsProgram(t *testing.T) {
	// --remove は残る部分を外側のキーフレームに広げる（消す区間は内側に縮む）
	src := testSource(t)
	info, _ := core.Scan(src, nil, nil)
	b := info.Boundaries()
	// キーフレームの間（境界 4 と 5 の途中 〜 境界 9 と 10 の途中）を消す
	t0, t1 := (b[4].T+b[5].T)/2, (b[9].T+b[10].T)/2
	dir := t.TempDir()
	out := filepath.Join(dir, "out.ts")
	r := runCLI(t, nil, "cut", src, "-o", out, "--remove", "--range", core.FmtTime(t0)+"-"+core.FmtTime(t1), "--join", "--json")
	if r.code != 0 {
		t.Fatalf("終了コード %d: %s", r.code, r.stderr)
	}
	want := filepath.Join(dir, "want.ts")
	last := len(b) - 1
	if _, err := core.Export(info, [][2]int64{{b[0].Pkt, b[5].Pkt}, {b[9].Pkt, b[last].Pkt}}, want, 0, nil, nil); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(mustRead(t, out), mustRead(t, want)) {
		t.Error("残る部分が、外側のキーフレーム（0〜5 と 9〜末尾）になっていない")
	}
	var v struct {
		Outputs []struct{ Path string } `json:"outputs"`
	}
	if json.Unmarshal([]byte(r.stdout), &v) != nil || len(v.Outputs) != 1 {
		t.Errorf("--json の結果が読めない: %s", r.stdout)
	}
}

func TestProject(t *testing.T) {
	// project-file.md 受入基準 7: プロジェクトを渡すと、GUI で書き出したのと同じ内容になる
	src := testSource(t)
	info, _ := core.Scan(src, nil, nil)
	b := info.Boundaries()
	dir := t.TempDir()
	proj := filepath.Join(dir, "p.ktk")
	p := &project.Project{Mode: project.ModeRemove, Output: project.ProjectOutput{Format: "m2ts", Join: true},
		Segments: []project.ProjectSegment{project.NewSegment(b, 3, 6), project.NewSegment(b, 10, 12)}}
	if err := project.SaveProject(proj, src, p); err != nil {
		t.Fatal(err)
	}
	// GUI と同じ: 消す区間の補集合を、プロジェクトの形式（m2ts）で 1 ファイルに
	want := filepath.Join(dir, "want.m2ts")
	keep := core.Complement([][2]int{{3, 6}, {10, 12}}, 0, len(b)-1)
	var pk [][2]int64
	for _, r := range keep {
		pk = append(pk, [2]int64{b[r[0]].Pkt, b[r[1]].Pkt})
	}
	if _, err := core.Export(info, pk, want, 192, nil, nil); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "out.m2ts")
	if r := runCLI(t, nil, "cut", "--project", proj, "-o", out); r.code != 0 {
		t.Fatalf("終了コード %d: %s", r.code, r.stderr)
	}
	if !bytes.Equal(mustRead(t, out), mustRead(t, want)) {
		t.Error("プロジェクトから書き出した中身が GUI と違う")
	}

	// 元ファイルが違えば止まり、--force なら警告して書き出す
	other := filepath.Join(dir, "other.ts")
	d := mustRead(t, src)
	d[len(d)-1] ^= 0xFF
	os.WriteFile(other, d, 0o644)
	out2 := filepath.Join(dir, "out2.m2ts")
	if r := runCLI(t, nil, "cut", other, "--project", proj, "-o", out2); r.code != 1 || !strings.Contains(r.stderr, "--force") {
		t.Errorf("元ファイルが違うのに終了コード %d: %s", r.code, r.stderr)
	}
	if r := runCLI(t, nil, "cut", other, "--project", proj, "-o", out2, "--force"); r.code != 0 || !strings.Contains(r.stderr, "警告") {
		t.Errorf("--force で終了コード %d: %s", r.code, r.stderr)
	}
}

func TestSmartCut(t *testing.T) {
	// 仕様: docs/spec/cli.md#cut-の指定
	// 仕様: docs/spec/smart-cut.md#受入基準
	src := testSource(t)
	info, err := core.Scan(src, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	fr, err := smartcut.LoadFrames(info)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	cases := []struct {
		name string
		args []string
		want int // フレーム数
	}{
		{"残す", []string{"--range", "1.1-2.3"}, fr.Nearest(2.3) - fr.Nearest(1.1)},
		{"消す", []string{"--remove", "--range", "1.1-2.3", "--join"}, fr.Len() - (fr.Nearest(2.3) - fr.Nearest(1.1))},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			out := filepath.Join(dir, c.name+".ts")
			r := runCLI(t, nil, append([]string{"cut", src, "-o", out, "--smart", "--json"}, c.args...)...)
			if r.code != 0 {
				t.Fatalf("終了コード %d: %s", r.code, r.stderr)
			}
			var v struct {
				Outputs []struct {
					Rebuilt *int `json:"rebuilt_frames"`
				} `json:"outputs"`
			}
			if err := json.Unmarshal([]byte(r.stdout), &v); err != nil || len(v.Outputs) != 1 || v.Outputs[0].Rebuilt == nil || *v.Outputs[0].Rebuilt == 0 {
				t.Errorf("結果が違う: %s", r.stdout)
			}
			o, _ := exec.Command("ffprobe", "-v", "error", "-count_frames", "-select_streams", "v:0",
				"-show_entries", "stream=nb_read_frames", "-of", "csv=p=0", out).Output()
			if n, _ := strconv.Atoi(strings.TrimSpace(string(o))); n != c.want {
				t.Errorf("フレーム数 %d、期待 %d", n, c.want)
			}
			e, _ := exec.Command("ffmpeg", "-v", "error", "-xerror", "-i", out, "-map", "0:v", "-f", "null", "-").CombinedOutput()
			if n := strings.Count(string(e), "mpeg2video"); n > 0 {
				t.Errorf("映像のデコードでエラーが %d 件", n)
			}
		})
	}
}

func TestConvert(t *testing.T) {
	// 仕様: docs/spec/cli.md#convert-の指定
	src := testSource(t)
	dir := t.TempDir()
	out := filepath.Join(dir, "out.mp4")
	r := runCLI(t, nil, "convert", src, "-o", out, "--range", "1-3", "--range", "5-6", "--join", "--quality", "small", "--json")
	if r.code != 0 {
		t.Fatalf("終了コード %d: %s", r.code, r.stderr)
	}
	o, _ := exec.Command("ffprobe", "-v", "error", "-show_entries", "format=duration:stream=codec_name", "-of", "default=nw=1", out).Output()
	if !strings.Contains(string(o), "codec_name=h264") || !strings.Contains(string(o), "codec_name=aac") {
		t.Errorf("出力 %s", o)
	}
	// MPEG-2 は入れ替えできない（終了コード 1）。コーデックの誤りは指定の誤り（終了コード 2）
	if r := runCLI(t, nil, "convert", src, "-o", filepath.Join(dir, "x.mp4"), "--remux"); r.code != 1 || !strings.Contains(r.stderr, "入れ替え") {
		t.Errorf("入れ替え: 終了コード %d: %s", r.code, r.stderr)
	}
	if r := runCLI(t, nil, "convert", src, "-o", filepath.Join(dir, "y.mp4"), "--codec", "vp9"); r.code != 2 {
		t.Errorf("コーデックの誤り: 終了コード %d", r.code)
	}
}

// 字幕の無い録画では、字幕が無い旨を出して終了コード 0。実際の録画の字幕は core のテストで確かめる。
// 仕様: docs/spec/cli.md#captions-の指定
func TestCaptionsNone(t *testing.T) {
	src := testSource(t)
	r := runCLI(t, nil, "captions", src)
	if r.code != exitOK || r.stdout != "" || !strings.Contains(r.stderr, "字幕がありません") {
		t.Errorf("終了コード %d・出力 %q・エラー %q", r.code, r.stdout, r.stderr)
	}
	if r := runCLI(t, nil, "captions", src, "--format", "ts"); r.code != exitUsage {
		t.Errorf("使えない指定で終了コード %d", r.code)
	}
}
