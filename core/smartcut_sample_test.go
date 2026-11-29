package core

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"math"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/yuki-untitled/kittoku/internal/sampletest"
)

// スマートカットの試作（地デジ MPEG-2）を、実際の録画で確かめる。サンプルか ffmpeg が無ければ skip。
// 失敗のメッセージには、サンプルの名前・フレームの番号・数値だけを出す。
// 仕様: docs/spec/smart-cut.md#受入基準
// 仕様: docs/spec/sample-tests.md

func mpeg2Samples(t *testing.T) []sampletest.Sample {
	t.Helper()
	if testing.Short() {
		t.Skip("時間がかかるため -short では skip")
	}
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg が無いため skip")
	}
	return sampletest.Filter(t, sampletest.List(t), "地デジ MPEG-2", func(s sampletest.Sample) bool {
		return s.Codec() == "MPEG-2"
	})
}

type smartSrc struct {
	info *TSInfo
	pics []Picture
	disp []Picture
}

func loadSmartSrc(t *testing.T, path string) *smartSrc {
	t.Helper()
	info, err := Scan(path, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if info.PCRPID == info.VideoPID {
		t.Skip("PCR が映像と同じ PID の録画には、試作はまだ対応していない")
	}
	pics, err := Pictures(info)
	if err != nil {
		t.Fatal(err)
	}
	return &smartSrc{info, pics, DisplayOrder(pics)}
}

// 区間を選ぶ: 受入基準 1 の例（100〜400）と、乱数の区間（短いものも含む）
func smartRanges(n int, seed int64) [][2]int {
	rs := [][2]int{}
	if n > 420 {
		rs = append(rs, [2]int{100, 400})
	}
	rng := rand.New(rand.NewSource(seed))
	for i := 0; i < 3 && n > 80; i++ {
		a := 3 + rng.Intn(n-70)
		b := a + 1 + rng.Intn(min(300, n-a-1))
		rs = append(rs, [2]int{a, b})
	}
	if n > 80 {
		a := 20 + rng.Intn(n-60)
		rs = append(rs, [2]int{a, a + 1 + rng.Intn(10)}) // 短い区間（全体を作り直す）
	}
	return rs
}

func TestSmartCut_Samples(t *testing.T) {
	for _, s := range mpeg2Samples(t) {
		t.Run(s.Name, func(t *testing.T) {
			src := loadSmartSrc(t, s.Path)
			for _, r := range smartRanges(len(src.disp), int64(len(src.disp))) {
				start, end := r[0], r[1]
				t.Run(fmt.Sprintf("%d-%d", start, end), func(t *testing.T) {
					out := filepath.Join(t.TempDir(), "out.ts")
					res, err := SmartExportMPEG2(context.Background(), src.info, src.pics, start, end, out, SmartOptions{FFmpeg: "ffmpeg"})
					if err != nil {
						t.Fatalf("書き出せない: %v", err)
					}
					checkSmartOutput(t, src, out, start, end, res)
				})
			}
		})
	}
}

func checkSmartOutput(t *testing.T, src *smartSrc, out string, start, end int, res *SmartResult) {
	t.Helper()
	if res.Lossless {
		// 両端がキーフレーム: 無劣化カットと同じになっていることは TestSmartCut_KeyframeBothEnds で確かめる
		if src.disp[start].Type != 'I' || (end < len(src.disp) && src.disp[end].Type != 'I') {
			t.Errorf("キーフレームでない端があるのに、無劣化カットになった")
		}
		return
	}
	// 受入基準 1: フレーム数が一致
	vinfo := ffprobeFields(t, out, "v:0", "nb_read_frames,field_order,display_aspect_ratio,start_time")
	oinfo := ffprobeFields(t, src.info.Path, "v:0", "field_order,display_aspect_ratio")
	if n, _ := strconv.Atoi(vinfo["nb_read_frames"]); n != end-start {
		t.Errorf("フレーム数 %d、期待 %d", n, end-start)
	}
	// 受入基準 5・6: フィールドの順番と表示アスペクト比が元と同じ
	if vinfo["field_order"] != oinfo["field_order"] || vinfo["display_aspect_ratio"] != oinfo["display_aspect_ratio"] {
		t.Errorf("フィールド %s / %s、アスペクト比 %s / %s（出力 / 元）", vinfo["field_order"], oinfo["field_order"],
			vinfo["display_aspect_ratio"], oinfo["display_aspect_ratio"])
	}
	// 受入基準 9: 音声と映像の開始時刻の差が、音声フレーム 1 つ分以内
	a := ffprobeFields(t, out, "a:0", "start_time,sample_rate")
	if sr, _ := strconv.ParseFloat(a["sample_rate"], 64); sr > 0 {
		vs, _ := strconv.ParseFloat(vinfo["start_time"], 64)
		as, _ := strconv.ParseFloat(a["start_time"], 64)
		if d := math.Abs(as - vs); d > 1024/sr+0.0005 {
			t.Errorf("音声と映像の開始の差 %.1f ミリ秒（音声フレーム %.1f ミリ秒）", d*1000, 1024/sr*1000)
		}
	}
	// 受入基準 3: 映像をエラーで止まる設定でデコードして、エラーが出ない
	e, _ := exec.Command("ffmpeg", "-v", "error", "-xerror", "-i", out, "-map", "0:v", "-f", "null", "-").CombinedOutput()
	if n := strings.Count(string(e), "mpeg2video"); n > 0 {
		t.Errorf("映像のデコードでエラーが %d 件", n)
	}
	// 受入基準 2: 作り直した絵のほかは、映像のデータが元と 1 バイトも違わない
	if diff := esDiffCount(t, src, out); diff != res.Rebuilt {
		t.Errorf("元と違う絵が %d 枚、作り直した絵は %d 枚", diff, res.Rebuilt)
	}
	// 受入基準 4: 作り直した絵も、元の同じ位置と見た目で区別できない（PSNR 35dB 以上）
	for i, v := range psnrFrames(t, src, out, start, end) {
		if v < 35 {
			t.Errorf("表示 %d 番目の PSNR %.1f dB", start+i, v)
		}
	}
	// デコーダのバッファ: 遅れて届く絵が無く、あふれない
	if late, occ, limit := vbvOf(t, out); late > 0 || occ > limit {
		t.Errorf("バッファ: 遅れる絵 %d 枚、最大 %d / %d バイト", late, occ, limit)
	}
}

func TestSmartCut_KeyframeBothEnds(t *testing.T) {
	// 受入基準 7: 両端がキーフレームなら、無劣化カットと 1 バイトも違わない
	s := mpeg2Samples(t)[0]
	src := loadSmartSrc(t, s.Path)
	var is []int
	for d, p := range src.disp {
		if p.Type == 'I' {
			is = append(is, d)
		}
	}
	if len(is) < 6 {
		t.Skip("キーフレームが少ない")
	}
	start, end := is[2], is[5]
	dir := t.TempDir()
	smart, plain := filepath.Join(dir, "smart.ts"), filepath.Join(dir, "plain.ts")
	res, err := SmartExportMPEG2(context.Background(), src.info, src.pics, start, end, smart, SmartOptions{FFmpeg: "ffmpeg"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Export(src.info, [][2]int64{{src.disp[start].Pkt, src.disp[end].Pkt}}, plain, 0, nil, nil); err != nil {
		t.Fatal(err)
	}
	a, _ := os.ReadFile(smart)
	b, _ := os.ReadFile(plain)
	if !res.Lossless || res.Rebuilt != 0 || !bytes.Equal(a, b) {
		t.Errorf("無劣化カットと違う（作り直し %d 枚）", res.Rebuilt)
	}
}

func ffprobeFields(t *testing.T, path, stream, fields string) map[string]string {
	t.Helper()
	args := []string{"-v", "error", "-select_streams", stream, "-show_entries", "stream=" + fields, "-of", "default=nw=1", path}
	if strings.Contains(fields, "nb_read_frames") {
		args = append([]string{"-count_frames"}, args...)
	}
	o, _ := exec.Command("ffprobe", args...).Output()
	m := map[string]string{}
	for _, l := range strings.Split(string(o), "\n") {
		if k, v, ok := strings.Cut(strings.TrimSpace(l), "="); ok {
			m[k] = v
		}
	}
	return m
}

// esDiffCount は、出力の絵のうち、元の同じ PTS の絵と ES が違うものの数。
func esDiffCount(t *testing.T, src *smartSrc, out string) int {
	t.Helper()
	oi, err := Scan(out, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	ops, _ := Pictures(oi)
	byPTS := map[int64]int{}
	for i, p := range src.pics {
		byPTS[p.PTS%pts33] = i
	}
	n := 0
	for i, p := range ops {
		k, ok := byPTS[p.PTS%pts33]
		if !ok {
			n++
			continue
		}
		next := oi.Total
		if i+1 < len(ops) {
			next = ops[i+1].Pkt
		}
		a, _ := readES(oi, p.Pkt, next)
		b, _ := readES(src.info, src.pics[k].Pkt, src.pkt(k+1))
		if !bytes.Equal(a, b) {
			n++
		}
	}
	return n
}

func (s *smartSrc) pkt(ci int) int64 {
	if ci >= len(s.pics) {
		return s.info.Total
	}
	return s.pics[ci].Pkt
}

// psnrFrames は、出力の各フレームと、元の表示 [start, end) の同じ位置のフレームの、輝度の PSNR（同じなら +Inf）。
// 両方を ffmpeg で輝度だけの生データにデコードし、1 枚ずつ比べる。
func psnrFrames(t *testing.T, src *smartSrc, out string, start, end int) []float64 {
	t.Helper()
	sel := fmt.Sprintf("select='between(pts\\,%d\\,%d)',", src.disp[start].PTS%pts33, src.disp[end-1].PTS%pts33)
	open := func(args ...string) (*bufio.Reader, func()) {
		cmd := exec.Command("ffmpeg", args...)
		r, _ := cmd.StdoutPipe()
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		return bufio.NewReaderSize(r, 1<<20), func() { cmd.Process.Kill(); cmd.Wait() }
	}
	raw := []string{"-pix_fmt", "gray", "-f", "rawvideo", "-"}
	ra, ca := open(append([]string{"-v", "error", "-i", out, "-map", "0:v", "-vf", "format=gray", "-fps_mode", "passthrough"}, raw...)...)
	defer ca()
	rb, cb := open(append([]string{"-v", "error", "-copyts", "-i", src.info.Path, "-map", "0:v", "-vf", sel + "format=gray", "-fps_mode", "passthrough"}, raw...)...)
	defer cb()
	w, h := 1440, 1080
	if seq, err := src.seq(); err == nil {
		w, h = seq.Width, seq.Height
	}
	fa, fb := make([]byte, w*h), make([]byte, w*h)
	var vals []float64
	for {
		_, ea := io.ReadFull(ra, fa)
		_, eb := io.ReadFull(rb, fb)
		if ea != nil || eb != nil {
			break
		}
		var se float64
		for i := range fa {
			d := float64(fa[i]) - float64(fb[i])
			se += d * d
		}
		if se == 0 {
			vals = append(vals, math.Inf(1))
		} else {
			vals = append(vals, 10*math.Log10(255*255/(se/float64(len(fa)))))
		}
	}
	if len(vals) != end-start {
		t.Errorf("PSNR を測れたフレームが %d 枚（期待 %d 枚）", len(vals), end-start)
	}
	return vals
}

func (s *smartSrc) seq() (*m2vSeq, error) {
	for ci, p := range s.pics {
		if p.Type == 'I' {
			es, err := readES(s.info, p.Pkt, s.pkt(ci+1))
			if err != nil {
				return nil, err
			}
			return parseSeq(es)
		}
	}
	return nil, fmt.Errorf("I が無い")
}

// vbvOf は、出力の映像について、DTS までに届かない絵の数と、デコーダのバッファの最大量・上限（バイト）を返す。
func vbvOf(t *testing.T, path string) (late int, maxOcc int, limit int) {
	t.Helper()
	info, err := Scan(path, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	ps, _ := Pictures(info)
	es, _ := readES(info, ps[0].Pkt, ps[min(len(ps)-1, 3)].Pkt)
	seq, err := parseSeq(es)
	if err != nil {
		t.Fatal(err)
	}
	limit = seq.VBVBufferBits / 8
	ats := newATS(info)
	f, _ := os.Open(path)
	defer f.Close()
	type arr struct {
		t   int64
		n   int
		pic int
	}
	var arrivals []arr
	sizes := make([]int, len(ps))
	lastArr := make([]int64, len(ps))
	k := 0
	c := &smartCut{info: info}
	c.forPackets(f, 0, info.Total, func(idx int64, p []byte) error {
		if int(p[1]&0x1F)<<8|int(p[2]) != info.VideoPID || idx < ps[0].Pkt {
			return nil
		}
		for k+1 < len(ps) && idx >= ps[k+1].Pkt {
			k++
		}
		n := len(payloadOf(p, 0))
		arrivals = append(arrivals, arr{ats.at(idx), n, k})
		sizes[k] += n
		lastArr[k] = ats.at(idx)
		return nil
	})
	for i := range ps {
		if lastArr[i] > ps[i].DTS*300 {
			late++
		}
	}
	// DTS の順に取り除く
	order := make([]int, len(ps))
	for i := range order {
		order[i] = i
	}
	sortByDTS(order, ps)
	occ, ri := 0, 0
	for _, a := range arrivals {
		for ri < len(order) && ps[order[ri]].DTS*300 <= a.t {
			occ -= sizes[order[ri]]
			ri++
		}
		occ += a.n
		maxOcc = max(maxOcc, occ)
	}
	return
}

func sortByDTS(order []int, ps []Picture) {
	for i := 1; i < len(order); i++ {
		for j := i; j > 0 && ps[order[j]].DTS < ps[order[j-1]].DTS; j-- {
			order[j], order[j-1] = order[j-1], order[j]
		}
	}
}
