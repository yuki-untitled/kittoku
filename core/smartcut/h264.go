package smartcut

// H.264（AVCHD など）のスマートカット。キーフレームは IDR だけとし、端の部分を、元と同じ形式の H.264 で作り直す。
//   - 先頭: 開始のフレームから、次の IDR の直前までを作り直す（作り直した部分は IDR から始まる）
//   - 末尾: 終了の直前の IDR から、終了のフレームの直前までを作り直す
//   - 作り直した部分は B フレームを使わず（符号化の順番 = 表示の順番）、元と別の SPS / PPS の番号を使う
//     （元の SPS / PPS と取り違えないように）。元に戻る IDR には、元の SPS / PPS を付け直す
// IDR 以外の I をキーフレームにしている H.264（open GOP）は、初版では扱わない。
// 仕様: docs/spec/smart-cut.md#書き出しの結果
// 仕様: docs/spec/smart-cut.md#対応する映像

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"

	"github.com/yuki-untitled/kittoku/core"
	"github.com/yuki-untitled/kittoku/i18n"
)

// h264NAL は、ES の中の NAL ユニット 1 つ（開始コードを含む [Start, End)）。
type h264NAL struct {
	Type       byte
	Start, End int
}

// h264NALs は、ES（Annex B）を NAL ユニットに分ける。
func h264NALs(es []byte) []h264NAL {
	var out []h264NAL
	i := 0
	for {
		k := bytes.Index(es[i:], []byte{0, 0, 1})
		if k < 0 {
			break
		}
		s := i + k
		if s > 0 && es[s-1] == 0 { // 4 バイトの開始コード
			s--
		}
		if len(out) > 0 {
			out[len(out)-1].End = s
		}
		h := i + k + 3
		if h >= len(es) {
			break
		}
		out = append(out, h264NAL{Type: es[h] & 0x1F, Start: s, End: len(es)})
		i = h
	}
	return out
}

// h264PicType は、アクセスユニットの最初のスライスから、絵の種類を返す。IDR は 'I'、それ以外は slice_type から 'P' / 'B'
// （IDR でない I は、後ろの絵が前の GOP を参照しうるので 'P' と同じに扱う）。
func h264PicType(es []byte) byte {
	for _, n := range h264NALs(es) {
		switch n.Type {
		case 5:
			return 'I'
		case 1:
			h := n.Start + 3
			if es[n.Start+2] == 0 {
				h++ // 4 バイトの開始コード
			}
			rbsp := es[h+1 : min(n.End, h+16)]
			_, bp, ok := core.ReadUE(rbsp, 0) // first_mb_in_slice
			if !ok {
				return 0
			}
			st, _, ok := core.ReadUE(rbsp, bp) // slice_type
			if !ok {
				return 0
			}
			if st%5 == 1 {
				return 'B'
			}
			return 'P'
		}
	}
	return 0
}

// h264Params は、元の H.264 の設定（作り直す部分を、元と同じ形式にするため）。
type h264Params struct {
	Field     string // "tff" / "bff" / "prog"
	Profile   string // ffmpeg の -profile:v（high / main など）
	Level     string // "4.0" など
	MaxRateK  int    // デコーダのバッファに入る速さの上限（kbps。レベルの上限）
	CPBBits   int    // デコーダのバッファの大きさ（ビット。レベルの上限）
	ParamSets []byte // 元の SPS と PPS（元に戻る IDR に付け直す）
}

// h264Levels は、レベルごとの、ビットレートの上限（kbps）とバッファの大きさ（kbit）（Baseline / Main の値。High は 1.25 倍）。
var h264Levels = map[int][2]int{
	30: {10000, 10000}, 31: {14000, 14000}, 32: {20000, 20000}, 40: {20000, 25000}, 41: {50000, 62500},
	42: {50000, 62500}, 50: {135000, 135000}, 51: {240000, 240000}, 52: {240000, 240000},
}

// probeH264 は、元の IDR のアクセスユニット（es）と、ffmpeg から見た映像の情報から、元の設定を読む。
func probeH264(ff, src string, es []byte) (*h264Params, error) {
	p := &h264Params{Field: "prog", Profile: "high", Level: "4.0"}
	var sps []byte
	for _, n := range h264NALs(es) {
		if n.Type == 7 || n.Type == 8 {
			p.ParamSets = append(p.ParamSets, es[n.Start:n.End]...)
		}
		if n.Type == 7 && sps == nil {
			sps = es[n.Start:n.End]
		}
	}
	if sps == nil {
		return nil, errors.New("smartcut: H.264 の SPS が見つかりません")
	}
	h := bytes.Index(sps, []byte{0, 0, 1}) + 3
	if h+3 >= len(sps) {
		return nil, errors.New("smartcut: H.264 の SPS が短すぎます")
	}
	profile, level := int(sps[h+1]), int(sps[h+3])
	high := 1.0
	switch profile {
	case 66:
		p.Profile = "baseline"
	case 77:
		p.Profile = "main"
	case 100:
		p.Profile, high = "high", 1.25
	default:
		return nil, fmt.Errorf("smartcut: この H.264 のプロファイル（%d）は作り直せません", profile)
	}
	p.Level = fmt.Sprintf("%d.%d", level/10, level%10)
	lim, ok := h264Levels[level]
	if !ok {
		lim = h264Levels[40]
	}
	p.MaxRateK, p.CPBBits = int(float64(lim[0])*high), int(float64(lim[1])*high)*1000
	// フィールドの順は ffmpeg の解析結果から読む（SEI まで読まなくてよいように）
	cmd := exec.Command(ff, "-hide_banner", "-i", src)
	core.HideWindow(cmd)
	out, _ := cmd.CombinedOutput() // 出力先が無いので必ず失敗する。情報は標準エラーに出る
	line := regexp.MustCompile(`Video: h264[^\n]*`).Find(out)
	switch {
	case bytes.Contains(line, []byte("top first")):
		p.Field = "tff"
	case bytes.Contains(line, []byte("bottom first")):
		p.Field = "bff"
	}
	return p, nil
}

// encodeH264 は、元の映像の [FromPTS, ToPTS]（表示の順、両端を含む）を、元と同じ形式の H.264 で作り直し、
// アクセスユニットを表示の順番（= 符号化の順番。B フレームを使わない）で返す。最初の絵は IDR になる。
func (j *encodeJob) encodeH264(ctx context.Context, p *h264Params) ([][]byte, error) {
	out := filepath.Join(j.TempDir, fmt.Sprintf("enc_%d_%d.264", j.FromPTS, j.Q))
	defer os.Remove(out)
	x264 := "keyint=100000:min-keyint=1:scenecut=0:bframes=0:sps-id=1:aud=1:repeat-headers=1:nal-hrd=vbr:force-cfr=1"
	setfield := "prog"
	if p.Field != "prog" {
		x264 += ":interlaced=1:" + p.Field + "=1"
		setfield = p.Field
	}
	args := []string{"-v", "error", "-copyts", "-i", j.Src, "-map", "0:v:0", "-an", "-sn", "-dn",
		"-vf", fmt.Sprintf("select='between(pts\\,%d\\,%d)',setfield=%s", j.FromPTS, j.ToPTS, setfield),
		"-fps_mode", "passthrough",
		"-c:v", "libx264", "-preset", "medium", "-pix_fmt", "yuv420p", "-profile:v", p.Profile, "-level", p.Level,
		"-crf", strconv.Itoa(10 + j.Q), // q が大きいほど粗い（バッファに収まらないときに上げる）
		"-maxrate", strconv.Itoa(p.MaxRateK) + "k", "-bufsize", strconv.Itoa(p.CPBBits/1000) + "k",
		"-x264-params", x264, "-f", "h264", "-y", out}
	cmd := exec.CommandContext(ctx, j.FFmpeg, args...)
	core.HideWindow(cmd)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("ffmpeg: %v: %s", err, core.LastLine(stderr.String()))
	}
	es, err := os.ReadFile(out)
	if err != nil {
		return nil, err
	}
	// アクセスユニットは AUD（NAL 9）で区切る
	var aus [][]byte
	nals := h264NALs(es)
	for i, n := range nals {
		if n.Type != 9 {
			continue
		}
		end := len(es)
		for _, m := range nals[i+1:] {
			if m.Type == 9 {
				end = m.Start
				break
			}
		}
		aus = append(aus, es[n.Start:end])
	}
	if len(aus) != j.Count {
		return nil, fmt.Errorf("ffmpeg が作った絵が %d 枚（期待 %d 枚）", len(aus), j.Count)
	}
	if h264PicType(aus[0]) != 'I' {
		return nil, errors.New("smartcut: 作り直した最初の絵が IDR ではありません")
	}
	return aus, nil
}

// withParamSets は、元に戻る IDR のアクセスユニットに、元の SPS / PPS が無ければ付ける
// （作り直した部分の SPS / PPS のあとで、元の絵を元の設定でデコードさせるため）。AUD があればその直後に入れる。
func (p *h264Params) withParamSets(au []byte) []byte {
	has := false
	at := 0
	for _, n := range h264NALs(au) {
		if n.Type == 7 {
			has = true
		}
		if n.Type == 9 {
			at = n.End
		}
	}
	if has {
		return au
	}
	out := append([]byte(nil), au[:at]...)
	out = append(out, p.ParamSets...)
	return append(out, au[at:]...)
}

// runH264 は、H.264 の 1 区間 [start, end)（表示の番号）を書き出す。
func (c *smartCut) runH264(start, end int, w *core.PktWriter) (*SmartResult, error) {
	K := start // 元のまま残す最初の IDR（表示の番号）
	headEnc := c.disp[start].Type != 'I'
	if headEnc {
		K = c.nextI(start)
	}
	L := -1 // 末尾を作り直すときの、作り直しの始まりの IDR
	if end < len(c.disp) && c.disp[end].Type != 'I' {
		for d := end - 1; d >= 0; d-- {
			if c.disp[d].Type == 'I' {
				L = d
				break
			}
		}
	}
	short := K < 0 || K >= end || (L >= 0 && L < K)

	lo, hi := start, end-1
	cLo, cHi := len(c.pics), 0
	for d := lo; d <= hi; d++ {
		cLo, cHi = min(cLo, c.disp[d].Coded), max(cHi, c.disp[d].Coded)
	}
	if err := c.prepare(cLo, cHi); err != nil {
		return nil, err
	}
	enc := func(from, to, q int) ([][]byte, error) {
		return c.job(from, to, nil, 0, q).encodeH264(c.ctx, c.h264)
	}
	var encHead, encTail func(q int) ([]smartItem, error)
	var headSlotsTo, copyFrom, copyTo, tailSlotsFrom int64
	if short {
		encHead = func(q int) ([]smartItem, error) {
			aus, err := enc(start, end-1, q)
			if err != nil {
				return nil, err
			}
			var items []smartItem
			for i, au := range aus {
				items = append(items, smartItem{es: au, pts: c.disp[start+i].PTS, dts: c.disp[start].PTS - c.frameDur + int64(i)*c.frameDur, hasDTS: true, rebuilt: true})
			}
			return items, nil
		}
		last := 0
		for d := start; d < end; d++ {
			last = max(last, c.disp[d].Coded)
		}
		headSlotsTo = c.pkt(last + 1)
		copyFrom, copyTo, tailSlotsFrom = headSlotsTo, headSlotsTo, headSlotsTo
		return c.write(w, start, end, encHead, nil, headSlotsTo, copyFrom, copyTo, tailSlotsFrom, nil)
	}

	cK := c.disp[K].Coded
	pK := c.pics[cK]
	kES, err := readES(c.info, pK.Pkt, c.pkt(cK+1))
	if err != nil {
		return nil, err
	}
	kWith := c.h264.withParamSets(kES)
	if headEnc || len(kWith) != len(kES) {
		// 先頭の部分（と、元に戻る IDR）を詰め直す
		encHead = func(q int) ([]smartItem, error) {
			var items []smartItem
			if headEnc {
				aus, err := enc(start, K-1, q)
				if err != nil {
					return nil, err
				}
				m := len(aus)
				for i, au := range aus {
					items = append(items, smartItem{es: au, pts: c.disp[start+i].PTS, dts: pK.DTS - int64(m-i)*c.frameDur, hasDTS: true, rebuilt: true})
				}
			}
			return append(items, smartItem{es: kWith, pts: pK.PTS, dts: pK.DTS, hasDTS: pK.DTS != pK.PTS}), nil
		}
		headSlotsTo = c.pkt(cK + 1)
		copyFrom = headSlotsTo
	} else {
		headSlotsTo, copyFrom = c.pkt(cK), c.pkt(cK)
	}
	copyTo, tailSlotsFrom = c.info.Total, c.info.Total
	if end < len(c.disp) {
		if L >= 0 {
			cL := c.disp[L].Coded
			copyTo = c.pkt(cL)
			tailSlotsFrom = copyTo
			prev := c.pics[cL-1] // 元のまま残す最後の絵（符号化の順番）
			encTail = func(q int) ([]smartItem, error) {
				aus, err := enc(L, end-1, q)
				if err != nil {
					return nil, err
				}
				var items []smartItem
				for i, au := range aus {
					items = append(items, smartItem{es: au, pts: c.disp[L+i].PTS, dts: prev.DTS + int64(i+1)*c.frameDur, hasDTS: true, rebuilt: true})
				}
				return items, nil
			}
		} else { // end は IDR: その前までを、元のまま写す
			copyTo = c.pkt(c.disp[end].Coded)
			tailSlotsFrom = copyTo
		}
	}
	return c.write(w, start, end, encHead, encTail, headSlotsTo, copyFrom, copyTo, tailSlotsFrom, nil)
}

// errH264OpenGOP は、IDR がほとんど無く、IDR でない I をキーフレームにしている H.264（初版では扱わない）。
func errH264OpenGOP() error { return i18n.Err("err.smart_h264_open_gop") }
