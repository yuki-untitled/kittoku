package convert

// MP4 への入れ替え（無劣化）と変換（かんたん設定）。
// 仕様: docs/spec/convert.md

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"github.com/yuki-untitled/kittoku/core"
	"github.com/yuki-untitled/kittoku/core/captions"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/yuki-untitled/kittoku/i18n"
)

// ConvertOptions は MP4 への書き出しの設定。
type ConvertOptions struct {
	FFmpeg  string
	Remux   bool   // true: 入れ替え（再エンコードなし）。false: 変換
	Codec   string // 変換のコーデック: "h264"（既定）/ "hevc" / "av1"
	Quality string // 変換の画質: "high" / "standard"（既定）/ "small"
	HD720   bool   // 変換で 1280×720 にする
	TempDir string
}

// SourceInfo は、ffmpeg から見た元の録画の情報。
type SourceInfo struct {
	Start      float64  // ffmpeg の時刻の基準（すべてのストリームで最も早い時刻）
	Interlaced bool     // 映像がインターレース
	Audio      []string // 音声の形式（"aac" "mp2" "ac3" "aac_latm" など）
	Captions   bool     // ARIB 字幕がある
	DataBcast  bool     // データ放送がある
}

var (
	reStart  = regexp.MustCompile(`Duration: .*?, start: (-?[0-9.]+)`)
	reVideo  = regexp.MustCompile(`Stream #0:\d+.*?: Video: .*`)
	reAudio  = regexp.MustCompile(`Stream #0:\d+.*?: Audio: ([a-z0-9_]+)`)
	reSubARB = regexp.MustCompile(`Stream #0:\d+.*?: Subtitle: arib_caption`)
	reData   = regexp.MustCompile(`Stream #0:\d+.*?: Data: `)
)

// ProbeSource は、ffmpeg に元の録画を読ませて、変換に必要な情報を取り出す。
func ProbeSource(ctx context.Context, ffmpeg, path string) (*SourceInfo, error) {
	cmd := exec.CommandContext(ctx, ffmpeg, "-hide_banner", "-i", path)
	core.HideWindow(cmd)
	out, _ := cmd.CombinedOutput() // 出力先が無いので必ず失敗する。情報は標準エラーに出る
	return parseProbe(string(out))
}

func parseProbe(s string) (*SourceInfo, error) {
	si := &SourceInfo{}
	m := reStart.FindStringSubmatch(s)
	if m == nil {
		return nil, fmt.Errorf("ffmpeg: %s", core.LastLine(s))
	}
	si.Start, _ = strconv.ParseFloat(m[1], 64)
	if v := reVideo.FindString(s); v != "" {
		si.Interlaced = strings.Contains(v, "top first") || strings.Contains(v, "bottom first") ||
			strings.Contains(v, "top coded first") || strings.Contains(v, "bottom coded first")
	}
	for _, a := range reAudio.FindAllStringSubmatch(s, -1) {
		si.Audio = append(si.Audio, a[1])
	}
	si.Captions = reSubARB.MatchString(s)
	si.DataBcast = reData.MatchString(s)
	return si, nil
}

// LosesData は、MP4 に入らないデータ放送があるか。書き出す前に警告するため。
// 字幕は MP4 の字幕トラックとして入れるので、失われるものに含めない。
// 仕様: docs/spec/convert.md#失われるものの事前の警告
func (s *SourceInfo) LosesData() bool { return s.DataBcast }

// CanRemux は、入れ替え（無劣化）できる映像かを返す（できなければ理由）。
// 仕様: docs/spec/convert.md#mp4-に入れ替え再エンコードなし
func CanRemux(info *core.TSInfo) error {
	if info.VideoType != core.VTH264 && info.VideoType != core.VTHEVC {
		return i18n.Err("err.remux_codec", info.CodecName())
	}
	return nil
}

// audioCopyable は、音声をそのまま MP4 に入れられるか（AAC・AC-3）。
func (s *SourceInfo) audioCopyable() bool {
	for _, a := range s.Audio {
		if a != "aac" && a != "ac3" && a != "eac3" {
			return false
		}
	}
	return true
}

// 画質の段階ごとの、品質の値（小さいほど高画質）。
// HEVC・AV1 の値は、同じ段階なら H.264 と見た目の画質（VMAF）がそろうように、実際の地デジ録画で合わせた。
var crfTable = map[string]map[string]int{
	"h264": {"high": 20, "standard": 23, "small": 27},
	"hevc": {"high": 21, "standard": 24, "small": 28},
	"av1":  {"high": 35, "standard": 40, "small": 46},
}

func (o *ConvertOptions) videoArgs() []string {
	codec, q := o.Codec, o.Quality
	if crfTable[codec] == nil {
		codec = "h264"
	}
	if _, ok := crfTable[codec][q]; !ok {
		q = "standard"
	}
	crf := strconv.Itoa(crfTable[codec][q])
	switch codec {
	case "hevc":
		return []string{"-c:v", "libx265", "-preset", "medium", "-crf", crf, "-tag:v", "hvc1", "-x265-params", "log-level=error"}
	case "av1":
		return []string{"-c:v", "libsvtav1", "-preset", "8", "-crf", crf}
	}
	return []string{"-c:v", "libx264", "-preset", "medium", "-crf", crf, "-profile:v", "high"}
}

// videoFilter は、インターレース解除（フィールドごとに 1 フレーム）と、表示アスペクト比どおりの大きさへの変換。
// 仕様: docs/spec/convert.md#かんたん設定既定の画面
func (o *ConvertOptions) videoFilter(si *SourceInfo) string {
	var f []string
	if si.Interlaced {
		f = append(f, "bwdif=mode=send_field:deint=all")
	}
	f = append(f, "scale=trunc(iw*sar/2)*2:ih", "setsar=1")
	if o.HD720 {
		f = append(f, "scale=-2:'min(720,ih)'")
	}
	f = append(f, "format=yuv420p")
	return strings.Join(f, ",")
}

// ConvertResult は、MP4 に書き出した結果。
type ConvertResult struct {
	Captions int // 入れた字幕の数
	Gaiji    int // 入れた字幕のうち、外字を「〓」に置き換えた数
}

// Convert は、区間 ranges をこの順につなげて、MP4 として outPath に書き出す。
// 元の録画に字幕があれば、字幕トラックとして入れる。progress には 0〜1 を渡す。
// 仕様: docs/spec/captions.md#mp4-に字幕を残す
func Convert(ctx context.Context, info *core.TSInfo, ranges []core.TimeRange, outPath string, opt ConvertOptions, progress func(float64)) (ConvertResult, error) {
	var res ConvertResult
	err := convert(ctx, info, ranges, outPath, opt, progress, &res)
	return res, err
}

func convert(ctx context.Context, info *core.TSInfo, ranges []core.TimeRange, outPath string, opt ConvertOptions, progress func(float64), res *ConvertResult) error {
	if opt.FFmpeg == "" {
		return i18n.Err("err.no_ffmpeg_convert")
	}
	if opt.Remux {
		if err := CanRemux(info); err != nil {
			return err
		}
	}
	var total float64
	for _, r := range ranges {
		total += r.End - r.Start
	}
	if total <= 0 {
		return i18n.Err("err.nothing_to_export")
	}
	si, err := ProbeSource(ctx, opt.FFmpeg, info.Path)
	if err != nil {
		return err
	}
	dir := opt.TempDir
	if dir == "" {
		if dir, err = os.MkdirTemp("", "kittoku-convert-"); err != nil {
			return err
		}
		defer os.RemoveAll(dir)
	}
	var parts []string
	var done float64
	for i, r := range ranges {
		part := filepath.Join(dir, fmt.Sprintf("part%03d.mp4", i))
		if len(ranges) == 1 {
			part = outPath + ".part"
		}
		dur := r.End - r.Start
		prog := func(t float64) {
			if progress != nil {
				progress(min(1, (done+t)/total))
			}
		}
		if opt.Remux {
			err = remuxPart(ctx, info, si, r, part, dir, opt, prog)
		} else {
			err = transcodePart(ctx, info, si, r, part, opt, prog)
		}
		if err != nil {
			os.Remove(part)
			if ctx.Err() != nil {
				return core.ErrCancel
			}
			return err
		}
		parts = append(parts, part)
		done += dur
	}
	if len(parts) > 1 {
		// 区間ごとの MP4 を、無劣化でつなぐ
		list := filepath.Join(dir, "concat.txt")
		var sb strings.Builder
		for _, p := range parts {
			fmt.Fprintf(&sb, "file '%s'\n", strings.ReplaceAll(p, "'", `'\''`))
		}
		if err := os.WriteFile(list, []byte(sb.String()), 0o644); err != nil {
			return err
		}
		args := []string{"-v", "error", "-y", "-f", "concat", "-safe", "0", "-i", list, "-map", "0", "-c", "copy",
			"-movflags", "+faststart", "-f", "mp4", outPath + ".part"}
		if err := runFFmpeg(ctx, opt.FFmpeg, args, 0, nil); err != nil {
			os.Remove(outPath + ".part")
			if ctx.Err() != nil {
				return core.ErrCancel
			}
			return err
		}
	}
	if si.Captions {
		if err := addCaptions(ctx, info, ranges, outPath+".part", dir, opt, res); err != nil {
			os.Remove(outPath + ".part")
			if ctx.Err() != nil {
				return core.ErrCancel
			}
			return err
		}
	}
	if err := os.Rename(outPath+".part", outPath); err != nil {
		os.Remove(outPath + ".part")
		return err
	}
	if progress != nil {
		progress(1)
	}
	return nil
}

// addCaptions は、区間に合わせた字幕を、MP4 の字幕トラック（既定ではオフ）として part に足す。
// 入れ替えでは区間がキーフレームに広がるので、広がったあとの時刻で切り出す。
// 仕様: docs/spec/captions.md#mp4-に字幕を残す
func addCaptions(ctx context.Context, info *core.TSInfo, ranges []core.TimeRange, part, dir string, opt ConvertOptions, res *ConvertResult) error {
	cs, err := captions.ReadCaptions(info, func() bool { return ctx.Err() != nil })
	if err != nil {
		return err
	}
	if opt.Remux {
		ranges = snappedRanges(info, ranges)
	}
	cs = captions.ClipCaptions(cs, ranges)
	if len(cs) == 0 {
		return nil
	}
	for _, c := range cs {
		if c.Gaiji > 0 {
			res.Gaiji++
		}
	}
	res.Captions = len(cs)
	srt := filepath.Join(dir, "subs.srt")
	f, err := os.Create(srt)
	if err != nil {
		return err
	}
	err = captions.WriteSRT(f, cs)
	f.Close()
	if err != nil {
		return err
	}
	tmp := part + ".sub.mp4"
	args := []string{"-v", "error", "-y", "-i", part, "-i", srt, "-map", "0", "-map", "1", "-c", "copy", "-c:s", "mov_text",
		"-metadata:s:s:0", "language=jpn", "-disposition:s:0", "0", "-movflags", "+faststart", "-f", "mp4", tmp}
	if err := runFFmpeg(ctx, opt.FFmpeg, args, 0, nil); err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, part)
}

// snappedRanges は、入れ替えで実際に書き出す（キーフレームに広げた）時刻の区間。
func snappedRanges(info *core.TSInfo, ranges []core.TimeRange) []core.TimeRange {
	b := info.Boundaries()
	tOf := func(pkt int64) float64 {
		i := sort.Search(len(b), func(i int) bool { return b[i].Pkt >= pkt })
		if i < len(b) {
			return b[i].T
		}
		return info.Duration
	}
	out := make([]core.TimeRange, len(ranges))
	for i, r := range ranges {
		s, e := core.SnapRange(info, r.Start, r.End)
		out[i] = core.TimeRange{Start: tOf(s), End: tOf(e)}
	}
	return out
}

// ffTime は、時刻（キーフレームの時刻と同じ基準）を、ffmpeg の時刻に直す。
func ffTime(info *core.TSInfo, si *SourceInfo, t float64) float64 {
	off := float64(info.FirstPTS)/90000 - si.Start
	if off < -float64(core.PTS33/2)/90000 {
		off += float64(core.PTS33) / 90000
	}
	return t + off
}

func audioArgs(si *SourceInfo, copyOK bool) []string {
	if copyOK && si.audioCopyable() {
		return []string{"-c:a", "copy"}
	}
	return []string{"-c:a", "aac", "-b:a", "192k"}
}

// transcodePart は、区間 r を変換して part（MP4）に書く。時刻はフレーム単位で正確に切る。
func transcodePart(ctx context.Context, info *core.TSInfo, si *SourceInfo, r core.TimeRange, part string, opt ConvertOptions, prog func(float64)) error {
	args := []string{"-v", "error", "-y", "-ss", fmt.Sprintf("%.6f", ffTime(info, si, r.Start)), "-i", info.Path,
		"-t", fmt.Sprintf("%.6f", r.End-r.Start), "-map", "0:v:0", "-map", "0:a?", "-sn", "-dn",
		"-vf", opt.videoFilter(si)}
	args = append(args, opt.videoArgs()...)
	// 変換のときは音声も作り直す。地デジの AAC は途中で構成が切り替わることがあり、そのまま MP4 に入れると乱れが残るため
	args = append(args, audioArgs(si, false)...)
	args = append(args, "-movflags", "+faststart", "-f", "mp4", part)
	return runFFmpeg(ctx, opt.FFmpeg, args, r.End-r.Start, prog)
}

// remuxPart は、区間 r をキーフレーム単位で切り出し（無劣化）、映像はそのまま MP4 に入れる。
func remuxPart(ctx context.Context, info *core.TSInfo, si *SourceInfo, r core.TimeRange, part, dir string, opt ConvertOptions, prog func(float64)) error {
	s, e := core.SnapRange(info, r.Start, r.End)
	ts := part + ".ts"
	defer os.Remove(ts)
	if _, err := core.Export(info, [][2]int64{{s, e}}, ts, 188, nil, func() bool { return ctx.Err() != nil }); err != nil {
		return err
	}
	args := []string{"-v", "error", "-y", "-i", ts, "-map", "0:v:0", "-map", "0:a?", "-sn", "-dn", "-c:v", "copy"}
	args = append(args, audioArgs(si, true)...)
	args = append(args, "-movflags", "+faststart", "-f", "mp4", part)
	return runFFmpeg(ctx, opt.FFmpeg, args, r.End-r.Start, prog)
}

// runFFmpeg は ffmpeg を動かし、進み具合（出力の時刻）を prog に渡す。
func runFFmpeg(ctx context.Context, ffmpeg string, args []string, dur float64, prog func(float64)) error {
	args = append([]string{"-nostdin", "-progress", "pipe:1", "-nostats"}, args...)
	cmd := exec.CommandContext(ctx, ffmpeg, args...)
	core.HideWindow(cmd)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	sc := bufio.NewScanner(stdout)
	for sc.Scan() {
		if v, ok := strings.CutPrefix(sc.Text(), "out_time_us="); ok && prog != nil && dur > 0 {
			if us, err := strconv.ParseInt(v, 10, 64); err == nil {
				prog(float64(us) / 1e6)
			}
		}
	}
	if err := cmd.Wait(); err != nil {
		if ctx.Err() != nil {
			return core.ErrCancel
		}
		return fmt.Errorf("ffmpeg: %v: %s", err, core.LastLine(stderr.String()))
	}
	return nil
}

// ConvertEstimate は、書き出しの目安。
type ConvertEstimate struct {
	Bytes   int64         // 出力のおおよその大きさ
	Elapsed time.Duration // おおよその処理時間
}

// EstimateConvert は、録画の数か所を数秒ずつ試しに変換して、出力の大きさと処理時間を見積もる。
// 仕様: docs/spec/convert.md#かんたん設定既定の画面
func EstimateConvert(ctx context.Context, info *core.TSInfo, ranges []core.TimeRange, opt ConvertOptions) (*ConvertEstimate, error) {
	var total float64
	for _, r := range ranges {
		total += r.End - r.Start
	}
	if total <= 0 {
		return nil, i18n.Err("err.nothing_to_export")
	}
	if opt.Remux {
		// 入れ替えは、TS の大きさとほぼ同じで、読み書きの時間だけかかる
		var pk int64
		for _, r := range ranges {
			s, e := core.SnapRange(info, r.Start, r.End)
			pk += e - s
		}
		return &ConvertEstimate{Bytes: pk * 188 * 97 / 100, Elapsed: time.Duration(float64(pk*188)/200e6*float64(time.Second)) + time.Second}, nil
	}
	si, err := ProbeSource(ctx, opt.FFmpeg, info.Path)
	if err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp(opt.TempDir, "kittoku-estimate-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	// 区間全体の 20%・50%・80% の位置から 3 秒ずつ
	const sample = 3.0
	var bytesSum, secSum float64
	var took time.Duration
	for i, frac := range []float64{0.2, 0.5, 0.8} {
		pos := frac * total
		var r core.TimeRange
		for _, rg := range ranges {
			if d := rg.End - rg.Start; pos < d {
				r = core.TimeRange{Start: rg.Start + pos, End: min(rg.End, rg.Start+pos+sample)}
				break
			} else {
				pos -= d
			}
		}
		if r.End-r.Start < 0.5 {
			continue
		}
		part := filepath.Join(dir, fmt.Sprintf("s%d.mp4", i))
		st := time.Now()
		if err := transcodePart(ctx, info, si, r, part, opt, nil); err != nil {
			return nil, err
		}
		took += time.Since(st)
		if fi, err := os.Stat(part); err == nil {
			bytesSum += float64(fi.Size())
			secSum += r.End - r.Start
		}
	}
	if secSum == 0 {
		return nil, i18n.Err("err.nothing_to_export")
	}
	return &ConvertEstimate{
		Bytes:   int64(bytesSum / secSum * total),
		Elapsed: time.Duration(float64(took) / secSum * total),
	}, nil
}
