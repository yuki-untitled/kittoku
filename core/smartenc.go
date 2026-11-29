package core

// スマートカットで、端の部分を ffmpeg で作り直す。
// 仕様: docs/spec/smart-cut.md#書き出しの結果
// 仕様: docs/spec/smart-cut.md#ffmpeg

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// encodeJob は、元の映像の [FromPTS, ToPTS]（表示の順、両端を含む）の絵を作り直す指示。
type encodeJob struct {
	FFmpeg   string
	Src      string // デコードする TS（元から切り出した一部）
	FromPTS  int64  // 90kHz（Src の中の生の PTS）
	ToPTS    int64
	Count    int   // 作り直す絵の数（FromPTS〜ToPTS の枚数）
	ForceI   []int // I にする絵（0 始まりの表示の順番）
	BFrames  int   // B フレームの最大の連続数（0 なら I と P だけ）
	Q        int   // 量子化の細かさ（小さいほど高画質）
	Seq      *m2vSeq
	TFF      bool // トップフィールドファースト
	AltScan  bool
	NonLinQ  bool
	IntraVLC bool
	DCPrec   int // intra_dc_precision（0〜3。8〜11 ビット）
	TempDir  string
}

// encode は ffmpeg で作り直し、絵を符号化の順番で返す。
func (j *encodeJob) encode(ctx context.Context) ([]m2vPicture, error) {
	out := filepath.Join(j.TempDir, fmt.Sprintf("enc_%d_%d.m2v", j.FromPTS, j.Q))
	defer os.Remove(out)
	var force []string
	for _, n := range j.ForceI {
		force = append(force, "eq(n,"+strconv.Itoa(n)+")")
	}
	forceExpr := "0"
	if len(force) > 0 {
		forceExpr = strings.Join(force, "+")
	}
	flags := "+ilme+ildct"
	if j.Seq.ProgressiveSeq {
		flags = ""
	}
	field := "bff"
	switch {
	case j.Seq.ProgressiveSeq:
		field = "prog"
	case j.TFF:
		field = "tff"
	}
	b2i := func(b bool) string {
		if b {
			return "1"
		}
		return "0"
	}
	args := []string{"-v", "error", "-copyts", "-i", j.Src, "-map", "0:v:0", "-an", "-sn", "-dn",
		"-vf", fmt.Sprintf("select='between(pts\\,%d\\,%d)',setfield=%s", j.FromPTS, j.ToPTS, field),
		"-fps_mode", "passthrough",
		"-c:v", "mpeg2video", "-pix_fmt", "yuv420p",
		"-g", "100000", "-bf", strconv.Itoa(j.BFrames), "-b_strategy", "0", "-sc_threshold", "1000000000",
		"-force_key_frames", "expr:" + forceExpr,
		"-q:v", strconv.Itoa(j.Q), "-qmin", "1", "-qmax", "28", // 非線形量子化は qmax 28 まで
		"-non_linear_quant", b2i(j.NonLinQ), "-alternate_scan", b2i(j.AltScan), "-intra_vlc", b2i(j.IntraVLC),
		"-intra_dc_precision", strconv.Itoa(j.DCPrec),
		"-intra_matrix", matrixArg(j.Seq.Intra), "-inter_matrix", matrixArg(j.Seq.NonIntra)}
	if flags != "" {
		args = append(args, "-flags", flags)
	}
	args = append(args, "-f", "mpeg2video", "-y", out)
	cmd := exec.CommandContext(ctx, j.FFmpeg, args...)
	hideWindow(cmd)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("ffmpeg: %v: %s", err, lastLine(stderr.String()))
	}
	es, err := os.ReadFile(out)
	if err != nil {
		return nil, err
	}
	pics := splitPictures(es)
	if len(pics) != j.Count {
		return nil, fmt.Errorf("ffmpeg が作った絵が %d 枚（期待 %d 枚）", len(pics), j.Count)
	}
	seq, err := parseSeq(es)
	if err != nil {
		return nil, err
	}
	if seq.Intra != j.Seq.Intra || seq.NonIntra != j.Seq.NonIntra || seq.Width != j.Seq.Width || seq.Height != j.Seq.Height {
		return nil, fmt.Errorf("ffmpeg の出力が元の映像の設定と合いません（%dx%d）", seq.Width, seq.Height)
	}
	return pics, nil
}

func lastLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.LastIndexByte(s, '\n'); i >= 0 {
		return s[i+1:]
	}
	return s
}
