package smartcut

// スマートカット（試作: 地デジの MPEG-2）。
// 仕様: docs/spec/smart-cut.md
//
// 方針
//   - 表示の順番で [start, end) の絵を、ちょうど書き出す
//   - 先頭: start がキーフレーム（I）でなければ、start から次の I（K）の直前までを作り直す。
//     K の直後の B（表示は K より前。open GOP で前の GOP を参照している）も作り直し、K は元のまま残す。
//     作り直した B は、ffmpeg が作った I（K とほぼ同じ絵）を参照して作られている。B はほかから参照されないので、誤差は広がらない
//   - 末尾: end の直前の絵がアンカー（I/P）でなければ、最後のアンカー（L）より後の絵を P として作り直す（L は元のまま）
//   - 区間が短く、間にキーフレームが無ければ、区間全体を作り直す
//   - 作り直した映像は、元の映像パケットの位置（すきま）に、各絵の DTS までに届くように詰める。
//     使わなかった位置はヌルパケットにして、ほかのパケット（音声・字幕・PCR）の時刻を変えない
//   - 音声は作り直さず、映像の端に最も近い音声 PES の境目で切る。字幕などは区間の時刻のものを残す

import (
	"context"
	"errors"
	"fmt"
	"github.com/yuki-untitled/kittoku/core"
	"io"
	"os"
	"sort"

	"github.com/yuki-untitled/kittoku/i18n"
)

// SmartOptions はスマートカットの設定。
type SmartOptions struct {
	FFmpeg  string
	TempDir string
	Q       int // 最初に試す量子化の細かさ（0 なら 2）
}

// SmartResult は、作り直した部分の情報。
type SmartResult struct {
	Rebuilt  int // 作り直した絵の数
	Q        int // 使った量子化の細かさ（大きいほうの値）
	Lossless bool
}

type smartItem struct {
	es       []byte
	pts, dts int64
	hasDTS   bool
	rebuilt  bool // 作り直した絵（false は元の絵を詰め直しただけ）
}

type smartCut struct {
	ctx      context.Context
	fr       *Frames
	info     *core.TSInfo
	pics     []Picture // 符号化の順番
	disp     []Picture // 表示の順番
	dispOf   []int     // 符号化の番号 → 表示の番号
	frameDur int64
	seq      *m2vSeq
	ext      m2vPicExt
	h264     *h264Params // H.264 のとき、元の設定
	vbvBits  int         // デコーダのバッファの大きさ（MPEG-2 は VBV、H.264 は CPB）
	opt      SmartOptions
	ats      *core.ATSTable
	src      string // デコード用に切り出した TS（ffmpeg に渡す）
	srcBase  int64  // src の先頭のパケット番号
	result   SmartResult
}

// Frames は、映像のすべての絵の一覧（フレーム単位で位置を扱うため）。
// 仕様: docs/spec/smart-cut.md#有効化と位置の指定
type Frames struct {
	Pics     []Picture // 符号化の順番
	Disp     []Picture // 表示の順番
	dispOf   []int     // 符号化の番号 → 表示の番号
	base     int64     // 最初の PTS（時刻 0 の位置。キーフレームの時刻と同じ基準）
	FrameDur int64     // 1 フレームの長さ（90kHz）
	first    int       // デコードできる最初のフレーム（表示の番号）
	h264     bool      // H.264（端の作り直し方が MPEG-2 と違う）
}

// LoadFrames は、映像の絵の一覧を作る。スマートカットに対応していない映像ならエラー。
func LoadFrames(info *core.TSInfo) (*Frames, error) {
	if err := SmartSupported(info); err != nil {
		return nil, err
	}
	pics, err := Pictures(info)
	if err != nil {
		return nil, err
	}
	if info.VideoType == core.VTH264 {
		// キーフレーム（IDR）が 2 つ以上無ければ、IDR でない I をキーフレームにしている（初版では扱わない）
		n := 0
		for _, p := range pics {
			if p.Type == 'I' {
				n++
			}
		}
		if n < 2 {
			return nil, errH264OpenGOP()
		}
	}
	f, err := NewFrames(pics)
	if f != nil {
		f.h264 = info.VideoType == core.VTH264
	}
	return f, err
}

func NewFrames(pics []Picture) (*Frames, error) {
	if len(pics) < 2 {
		return nil, i18n.Err("err.nothing_to_export")
	}
	f := &Frames{Pics: pics, Disp: DisplayOrder(pics)}
	f.dispOf = make([]int, len(pics))
	for d, p := range f.Disp {
		f.dispOf[p.Coded] = d
	}
	f.base = f.Disp[0].PTS
	// 録画が GOP の途中から始まっていると、最初の I より前に表示されるフレームは、参照先がファイルに無くデコードできない
	f.first = len(f.Disp)
	for _, p := range pics {
		if p.Type == 'I' {
			f.first = f.dispOf[p.Coded]
			break
		}
	}
	var diffs []int64
	for i := 1; i < len(f.Disp) && i < 200; i++ {
		diffs = append(diffs, f.Disp[i].PTS-f.Disp[i-1].PTS)
	}
	sort.Slice(diffs, func(a, b int) bool { return diffs[a] < diffs[b] })
	f.FrameDur = diffs[len(diffs)/2]
	return f, nil
}

// Len はフレームの数。
func (f *Frames) Len() int { return len(f.Disp) }

// Time は、表示の番号 d のフレームの時刻（秒。ファイルの先頭が 0）。d が Len() ならファイルの末尾。
func (f *Frames) Time(d int) float64 {
	if d >= len(f.Disp) {
		return float64(f.Disp[len(f.Disp)-1].PTS-f.base+f.FrameDur) / 90000
	}
	return float64(f.Disp[d].PTS-f.base) / 90000
}

// Nearest は、時刻 t（秒）に最も近いフレームの番号（0〜Len()）を返す。
func (f *Frames) Nearest(t float64) int {
	v := f.base + int64(t*90000+0.5)
	k := sort.Search(len(f.Disp), func(i int) bool { return f.Disp[i].PTS >= v })
	if k > 0 && (k == len(f.Disp) || v-f.Disp[k-1].PTS < f.Disp[k].PTS-v) {
		k--
	}
	if k == len(f.Disp)-1 && v >= f.Disp[k].PTS+f.FrameDur/2 {
		k = len(f.Disp)
	}
	return k
}

// FirstDecodable は、デコードできる最初のフレームの番号。これより前のフレームは、スマートカットでは書き出さない。
func (f *Frames) FirstDecodable() int { return f.first }

// IsKey は、表示の番号 d がキーフレーム（I）か（末尾もキーフレーム扱い）。
func (f *Frames) IsKey(d int) bool { return d >= len(f.Disp) || f.Disp[d].Type == 'I' }

// SmartSupported は、スマートカットできる映像かを返す（できなければ理由）。
// 仕様: docs/spec/smart-cut.md#対応する映像
func SmartSupported(info *core.TSInfo) error {
	if info.VideoType != core.VTMPEG2 && info.VideoType != core.VTH264 {
		return i18n.Err("err.smart_codec", info.CodecName())
	}
	return nil
}

// SmartExport は、表示の番号の区間 segs（[start, end)）を、この順につなげて outPath に書き出す。
// 両端がキーフレームの区間は、無劣化カットとまったく同じに書く（受入基準 7）。
// outPSize は 188 / 192 / 0（元と同じ）。
// 仕様: docs/spec/smart-cut.md#書き出しの結果
func SmartExport(ctx context.Context, info *core.TSInfo, fr *Frames, segs [][2]int, outPath string, outPSize int, opt SmartOptions, progress func(float64)) (*SmartResult, error) {
	if err := SmartSupported(info); err != nil {
		return nil, err
	}
	if opt.Q <= 0 {
		opt.Q = 2
	}
	var total int64
	var clipped [][2]int
	for _, sg := range segs {
		if sg[0] < 0 || sg[1] > fr.Len() || sg[0] >= sg[1] {
			return nil, i18n.Err("err.nothing_to_export")
		}
		// デコードできないフレーム（録画の先頭）は作り直せないので、区間から外す
		sg[0] = max(sg[0], fr.first)
		if sg[0] >= sg[1] {
			continue
		}
		clipped = append(clipped, sg)
		total += fr.pktOfDisp(sg[1], info) - fr.Disp[sg[0]].Pkt
	}
	segs = clipped
	if len(segs) == 0 {
		return nil, i18n.Err("err.nothing_to_export")
	}
	src, err := os.Open(info.Path)
	if err != nil {
		return nil, err
	}
	defer src.Close()
	res := &SmartResult{Lossless: true}
	var done int64
	cancel := func() bool { return ctx.Err() != nil }
	err = core.WriteAtomic(outPath, func(dst io.Writer) error {
		w := core.NewPktWriter(info, dst, outPSize)
		for _, sg := range segs {
			start, end := sg[0], sg[1]
			n := fr.pktOfDisp(end, info) - fr.Disp[start].Pkt
			if fr.IsKey(start) && fr.IsKey(end) {
				if _, err := w.CopySeg(src, fr.Disp[start].Pkt, fr.pktOfDisp(end, info), func(b int64) {
					if progress != nil && total > 0 {
						progress(float64(done*int64(info.PSize)+b) / float64(total*int64(info.PSize)))
					}
				}, cancel); err != nil {
					return err
				}
			} else {
				c := &smartCut{ctx: ctx, info: info, fr: fr, pics: fr.Pics, disp: fr.Disp, dispOf: fr.dispOf,
					frameDur: fr.FrameDur, opt: opt, ats: core.NewATS(info)}
				r, err := c.run(start, end, w)
				if err != nil {
					return err
				}
				res.Lossless = false
				res.Rebuilt += r.Rebuilt
				res.Q = max(res.Q, r.Q)
			}
			if err := w.Flush(); err != nil {
				return err
			}
			done += n
			if progress != nil && total > 0 {
				progress(float64(done) / float64(total))
			}
		}
		return w.Flush()
	})
	if err != nil {
		return nil, err
	}
	return res, nil
}

// pktOfDisp は、表示の番号 d のキーフレームが始まるパケット（d が末尾ならファイルの末尾）。
func (f *Frames) pktOfDisp(d int, info *core.TSInfo) int64 {
	if d >= len(f.Disp) {
		return info.Total
	}
	return f.Disp[d].Pkt
}

// SmartExportMPEG2 は、表示の番号で [start, end) の 1 区間を書き出す（試作のテスト用）。
func SmartExportMPEG2(ctx context.Context, info *core.TSInfo, pics []Picture, start, end int, outPath string, opt SmartOptions) (*SmartResult, error) {
	fr, err := NewFrames(pics)
	if err != nil {
		return nil, err
	}
	return SmartExport(ctx, info, fr, [][2]int{{start, end}}, outPath, 0, opt, nil)
}

// leadingBs は、符号化の番号 ci の I の直後に続く、表示が I より前の B の数。
func (c *smartCut) leadingBs(ci int) int {
	n := 0
	for k := ci + 1; k < len(c.pics) && c.pics[k].Type == 'B' && c.pics[k].PTS < c.pics[ci].PTS; k++ {
		n++
	}
	return n
}

func (c *smartCut) nextI(d int) int {
	for k := d + 1; k < len(c.disp); k++ {
		if c.disp[k].Type == 'I' {
			return k
		}
	}
	return -1
}

func (c *smartCut) run(start, end int, w *core.PktWriter) (*SmartResult, error) {
	if c.opt.TempDir == "" {
		dir, err := os.MkdirTemp("", "kittoku-smart-")
		if err != nil {
			return nil, err
		}
		defer os.RemoveAll(dir)
		c.opt.TempDir = dir
	}
	if c.info.VideoType == core.VTH264 {
		return c.runH264(start, end, w)
	}

	// ---- 先頭の計画 ----
	K := start // 元のまま残す最初の I（表示の番号）
	headEnc := false
	if c.disp[start].Type != 'I' {
		headEnc = true
		K = c.nextI(start)
		for K >= 0 {
			nb := c.leadingBs(c.disp[K].Coded)
			n := K - start
			if (nb == 2 && n >= 3+n%3) || nb == 0 {
				break
			}
			K = c.nextI(K)
		}
	}
	// ---- 末尾の計画 ----
	L := -1 // 元のまま残す最後のアンカー（表示の番号）
	if end < len(c.disp) {
		for d := end - 1; d >= 0; d-- {
			if t := c.disp[d].Type; t == 'I' || t == 'P' {
				L = d
				break
			}
		}
	}
	short := K < 0 || K >= end || (end < len(c.disp) && L < K)

	// 読み込む範囲（ffmpeg のデコード用と、パケットの詰め直し用）
	lo, hi := start, end-1
	for lo > 0 && start-lo < 60 {
		lo--
	}
	for hi < len(c.disp)-1 && hi-(end-1) < 45 {
		hi++
	}
	cLo, cHi := len(c.pics), 0
	for d := lo; d <= hi; d++ {
		cLo, cHi = min(cLo, c.disp[d].Coded), max(cHi, c.disp[d].Coded)
	}
	if err := c.prepare(cLo, cHi); err != nil {
		return nil, err
	}

	var encHead, encTail func(q int) ([]smartItem, error)
	var headSlotsTo, copyFrom, copyTo, tailSlotsFrom int64
	var dropVideo [][2]int64 // 元の映像パケットのうち、書き出さない範囲
	switch {
	case short:
		encHead = func(q int) ([]smartItem, error) { return c.encodeShort(start, end, q) }
		// 区間に含まれる最後の絵の次の絵まで、すきまとして使える
		last := 0
		for d := start; d < end; d++ {
			last = max(last, c.disp[d].Coded)
		}
		headSlotsTo = c.pkt(last + 1)
		copyFrom, copyTo = headSlotsTo, headSlotsTo
		tailSlotsFrom = headSlotsTo
	default:
		cK := c.disp[K].Coded
		nb := c.leadingBs(cK)
		if headEnc {
			encHead = func(q int) ([]smartItem, error) { return c.encodeHead(start, K, nb, q) }
			headSlotsTo = c.pkt(cK + nb + 1)
			copyFrom = headSlotsTo
		} else {
			// start が I: その直後の、表示が start より前の B は書き出さない
			headSlotsTo = c.pkt(cK)
			copyFrom = c.pkt(cK)
			if nb > 0 {
				dropVideo = append(dropVideo, [2]int64{c.pkt(cK + 1), c.pkt(cK + nb + 1)})
			}
		}
		copyTo, tailSlotsFrom = c.info.Total, c.info.Total
		if end < len(c.disp) {
			cL := c.disp[L].Coded
			nbL := 0
			for k := cL + 1; k < len(c.pics) && c.pics[k].Type == 'B' && c.pics[k].PTS < c.pics[cL].PTS; k++ {
				nbL++
			}
			copyTo = c.pkt(cL + nbL + 1)
			tailSlotsFrom = copyTo
			if end-1 > L {
				lastKept := c.pics[cL+nbL]
				encTail = func(q int) ([]smartItem, error) { return c.encodeTail(L, end, lastKept, q) }
			}
		}
	}
	return c.write(w, start, end, encHead, encTail, headSlotsTo, copyFrom, copyTo, tailSlotsFrom, dropVideo)
}

// pkt は、符号化の番号 ci の絵が始まるパケット番号（範囲外ならファイルの末尾）。
func (c *smartCut) pkt(ci int) int64 {
	if ci >= len(c.pics) {
		return c.info.Total
	}
	return c.pics[ci].Pkt
}

// prepare は、符号化の番号 [cLo, cHi] を含む元の一部を切り出し（ffmpeg のデコード用）、元の映像の設定を読む。
func (c *smartCut) prepare(cLo, cHi int) error {
	// 先頭は、cLo より前の I から（open GOP の B もデコードできるように、もう 1 つ前の I から）
	from := cLo
	for n := 0; from > 0 && n < 2; {
		from--
		if c.pics[from].Type == 'I' {
			n++
		}
	}
	to := c.pkt(cHi + 1)
	c.srcBase = c.pics[from].Pkt
	c.src = fmt.Sprintf("%s/src.ts", c.opt.TempDir)
	if _, err := core.Export(c.info, [][2]int64{{c.srcBase, to}}, c.src, 0, nil, nil); err != nil {
		return err
	}
	// 元の映像の設定は、範囲の中の I から読む
	for ci := from; ci <= cHi; ci++ {
		if c.pics[ci].Type != 'I' {
			continue
		}
		es, err := readES(c.info, c.pics[ci].Pkt, c.pkt(ci+1))
		if err != nil {
			return err
		}
		if c.info.VideoType == core.VTH264 {
			if c.h264, err = probeH264(c.opt.FFmpeg, c.src, es); err != nil {
				return err
			}
			c.vbvBits = c.h264.CPBBits
			return nil
		}
		if c.seq, err = parseSeq(es); err != nil {
			return err
		}
		var ok bool
		if c.ext, ok = parsePicExt(es); !ok {
			return errors.New("smartcut: picture_coding_extension が見つかりません")
		}
		c.vbvBits = c.seq.VBVBufferBits
		return nil
	}
	return errors.New("smartcut: 範囲に I フレームがありません")
}

func (c *smartCut) job(from, to int, forceI []int, bf, q int) *encodeJob {
	return &encodeJob{FFmpeg: c.opt.FFmpeg, Src: c.src, FromPTS: c.disp[from].PTS % core.PTS33, ToPTS: c.disp[to].PTS % core.PTS33,
		Count: to - from + 1, ForceI: forceI, BFrames: bf, Q: q, Seq: c.seq,
		TFF: c.ext.TFF, AltScan: c.ext.AltScan, NonLinQ: c.ext.QScale, IntraVLC: c.ext.IntraVLC, DCPrec: c.ext.DCPrec,
		TempDir: c.opt.TempDir}
}

// encodeHead は、表示の番号 [start, K) を作り直す。K の直後の B（nb 枚）は K の後ろに置く。
func (c *smartCut) encodeHead(start, K, nb, q int) ([]smartItem, error) {
	n := K - start
	var force []int
	if r := n % 3; nb > 0 && r > 0 {
		force = append(force, r) // B 2 枚が K の直前に来るよう、周期を合わせる
	}
	to := K
	if nb == 0 {
		to = K - 1
	} else {
		force = append(force, n)
	}
	cK := c.disp[K].Coded
	kES, err := readES(c.info, c.pics[cK].Pkt, c.pkt(cK+1))
	if err != nil {
		return nil, err
	}
	pics, err := c.encodeRetry(start, to, force, 2, q)
	if err != nil {
		return nil, err
	}
	// pics は符号化の順番。ffmpeg の I（表示の番号 K）を探し、その前と後ろに分ける
	var before, after []encPic
	seenK := false
	for _, p := range pics {
		if nb > 0 && p.Type == 'I' && p.disp == n {
			seenK = true
			continue
		}
		if seenK {
			after = append(after, p)
		} else {
			before = append(before, p)
		}
	}
	if len(after) != nb {
		return nil, fmt.Errorf("smartcut: K の後ろの B が %d 枚（期待 %d 枚）", len(after), nb)
	}
	var items []smartItem
	m := len(before)
	pK := c.pics[cK]
	for i, p := range before {
		d := start + p.disp
		setTRef(p.Data, d-start)
		es := p.Data
		if i == 0 {
			es = append(append(append([]byte(nil), c.seq.Raw...), gopHeader(true)...), es...)
		}
		items = append(items, smartItem{es: es, pts: c.disp[d].PTS, dts: pK.DTS - int64(m-i)*c.frameDur, hasDTS: true, rebuilt: true})
	}
	items = append(items, smartItem{es: kES, pts: pK.PTS, dts: pK.DTS, hasDTS: true})
	for i, p := range after {
		orig := c.pics[cK+1+i] // 元の B（同じ表示の位置）
		setTRef(p.Data, orig.TRef)
		items = append(items, smartItem{es: p.Data, pts: orig.PTS, dts: orig.DTS, hasDTS: orig.DTS != orig.PTS, rebuilt: true})
	}
	return items, nil
}

// encodeTail は、表示の番号 (L, end) を P として作り直す。lastKept は元のまま残す最後の絵（符号化の順番で最後）。
func (c *smartCut) encodeTail(L, end int, lastKept Picture, q int) ([]smartItem, error) {
	pics, err := c.encodeRetry(L, end-1, nil, 0, q)
	if err != nil {
		return nil, err
	}
	tref0 := c.disp[L].TRef
	var items []smartItem
	k := 0
	for _, p := range pics {
		if p.Type == 'I' {
			continue // L の代わりに ffmpeg が作った I は使わない（元の L を残す）
		}
		k++
		setTRef(p.Data, tref0+k)
		items = append(items, smartItem{es: p.Data, pts: c.disp[L+k].PTS, dts: lastKept.DTS + int64(k)*c.frameDur, hasDTS: true, rebuilt: true})
	}
	return items, nil
}

// encodeShort は、表示の番号 [start, end) をすべて作り直す。
func (c *smartCut) encodeShort(start, end, q int) ([]smartItem, error) {
	pics, err := c.encodeRetry(start, end-1, nil, 2, q)
	if err != nil {
		return nil, err
	}
	var items []smartItem
	for i, p := range pics {
		d := start + p.disp
		setTRef(p.Data, d-start)
		es := p.Data
		if i == 0 {
			es = append(append(append([]byte(nil), c.seq.Raw...), gopHeader(true)...), es...)
		}
		items = append(items, smartItem{es: es, pts: c.disp[d].PTS, dts: c.disp[start].PTS - c.frameDur + int64(i)*c.frameDur, hasDTS: true, rebuilt: true})
	}
	return items, nil
}

// encPic は、ffmpeg が作った絵と、その表示の番号（作り直す範囲の先頭からの数）。
type encPic struct {
	m2vPicture
	disp int
}

// encodeRetry は、ffmpeg で（量子化の細かさ q で）表示の番号 [from, to] を作り直し、符号化の順番で返す。表示の番号は GOP ごとの temporal_reference から求める。
func (c *smartCut) encodeRetry(from, to int, force []int, bf, q int) ([]encPic, error) {
	pics, err := c.job(from, to, force, bf, q).encode(c.ctx)
	if err != nil {
		return nil, err
	}
	// ffmpeg は I（強制した I を含む）ごとに GOP を始める。GOP の中では temporal_reference が表示の順番
	var out []encPic
	gopBase := 0
	maxInGOP := -1
	for i, p := range pics {
		if p.Type == 'I' && i > 0 {
			gopBase += maxInGOP + 1
			maxInGOP = -1
		}
		maxInGOP = max(maxInGOP, p.TRef)
		out = append(out, encPic{p, gopBase + p.TRef})
	}
	return out, nil
}

// write は、元のパケットを読みながら、映像のパケットを詰め直して書き出す。
func (c *smartCut) write(w *core.PktWriter, start, end int, encHead, encTail func(q int) ([]smartItem, error),
	headSlotsTo, copyFrom, copyTo, tailSlotsFrom int64, dropVideo [][2]int64) (*SmartResult, error) {
	info := c.info
	startT := c.disp[start].PTS
	endT := c.disp[end-1].PTS + c.frameDur
	if end < len(c.disp) {
		endT = c.disp[end].PTS
	}

	// 映像のパケットの位置（すきま）を集める
	scanFrom := c.pics[max(0, c.disp[start].Coded-60)].Pkt
	scanTo := min(info.Total, tailSlotsFrom+int64(40000))
	if copyTo < info.Total {
		scanTo = min(info.Total, copyTo+40000)
	}
	f, err := os.Open(info.Path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var videoSlots []int64
	slotBytes := map[int64]int{}
	pcrSlot := map[int64]bool{} // PCR を運ぶ映像パケット（作り直した絵には使わない）
	pesOf := map[int][]pesStart{}
	if err := c.forPackets(f, scanFrom, scanTo, func(idx int64, p, _ []byte) error {
		pid := int(p[1]&0x1F)<<8 | int(p[2])
		if pid == info.VideoPID {
			if hasPCR(p) {
				pcrSlot[idx] = true
			}
			videoSlots = append(videoSlots, idx)
			slotBytes[idx] = len(core.PayloadOf(p, 0))
			return nil
		}
		if p[1]&0x40 != 0 && pid != 0 && pid != info.PMTPID {
			pl := core.PayloadOf(p, 0)
			if len(pl) >= 9 && pl[0] == 0 && pl[1] == 0 && pl[2] == 1 {
				pts, _, has, _, _ := parsePESTimes(pl)
				pesOf[pid] = append(pesOf[pid], pesStart{idx, pts, has, pl[3]})
			}
		}
		return nil
	}); err != nil {
		return nil, err
	}

	copied := func(idx int64) bool {
		if idx < copyFrom || idx >= copyTo {
			return false
		}
		for _, r := range dropVideo {
			if idx >= r[0] && idx < r[1] {
				return false
			}
		}
		return true
	}
	// 機械による時刻の補間の差を見込んで、バッファは上限の 95% までにする。
	// ただし元の録画がそれを超えている場所では、元の録画の同じ場所の最大量までは認める（元より悪くしない）
	vbvLimit := c.vbvBits / 8 * 95 / 100
	assign := map[int64][]byte{}
	firstUsed, lastUsed := copyFrom, copyTo-1

	// 先頭の部分: 後ろから、各絵の DTS に間に合う一番遅い位置へ詰め、バッファがあふれなければ採用する。
	// あふれる・収まらないときは、量子化を粗くして作り直す。仕様: docs/spec/smart-cut.md#書き出しの結果
	if encHead != nil {
		var slots []int64
		for _, s := range videoSlots {
			if s < headSlotsTo && !pcrSlot[s] {
				slots = append(slots, s)
			}
		}
		var lastErr error
		ok := false
		for _, q := range qSteps(c.opt.Q) {
			items, err := encHead(q)
			if err != nil {
				return nil, err
			}
			as, first, err := c.placeBackward(items, slots)
			if err != nil {
				lastErr = err
				continue
			}
			// 先頭は空のバッファから始まる。作り直した絵が取り除かれるまでを確かめる
			var maxDTS int64
			for _, it := range items {
				maxDTS = max(maxDTS, it.dts)
			}
			orig := c.simulateVBV(videoSlots, slotBytes, nil, func(int64) bool { return true }, first, maxDTS*300)
			if occ := c.simulateVBV(videoSlots, slotBytes, as, copied, first, maxDTS*300); occ > max(vbvLimit, orig) {
				lastErr = fmt.Errorf("smartcut: 先頭の部分でデコーダのバッファがあふれます（%d / %d バイト）", occ, vbvLimit)
				continue
			}
			for k, v := range as {
				assign[k] = v
			}
			firstUsed, ok = first, true
			c.result.Rebuilt += countRebuilt(items)
			c.result.Q = max(c.result.Q, q)
			break
		}
		if !ok {
			return nil, lastErr
		}
	}
	if encTail != nil {
		var slots []int64
		for _, s := range videoSlots {
			if s >= tailSlotsFrom && !pcrSlot[s] {
				slots = append(slots, s)
			}
		}
		var lastErr error
		ok := false
		for _, q := range qSteps(c.opt.Q) {
			items, err := encTail(q)
			if err != nil {
				return nil, err
			}
			as, _, err := c.placeBackward(items, slots)
			if err != nil {
				lastErr = err
				continue
			}
			var maxDTS, last int64
			for _, it := range items {
				maxDTS = max(maxDTS, it.dts)
			}
			for k := range as {
				last = max(last, k)
			}
			// 末尾は、少し前から元の流れでバッファを満たしてから確かめる
			warm := tailSlotsFrom
			for i := len(videoSlots) - 1; i >= 0; i-- {
				if videoSlots[i] < tailSlotsFrom && c.ats.At(videoSlots[i]) < c.ats.At(tailSlotsFrom)-2*27000000 {
					warm = videoSlots[i]
					break
				}
			}
			warm = max(warm, firstUsed)
			orig := c.simulateVBV(videoSlots, slotBytes, nil, func(int64) bool { return true }, warm, maxDTS*300)
			if occ := c.simulateVBV(videoSlots, slotBytes, as, copied, warm, maxDTS*300); occ > max(vbvLimit, orig) {
				lastErr = fmt.Errorf("smartcut: 末尾の部分でデコーダのバッファがあふれます（%d / %d バイト）", occ, vbvLimit)
				continue
			}
			for k, v := range as {
				assign[k] = v
			}
			lastUsed, ok = last, true
			c.result.Rebuilt += countRebuilt(items)
			c.result.Q = max(c.result.Q, q)
			break
		}
		if !ok {
			return nil, lastErr
		}
	}

	// 音声・字幕など、時刻のある PES の残す範囲
	type keepRange struct{ from, to int64 }
	keepPES := map[int][]keepRange{}
	A, Z := firstUsed, lastUsed
	for pid, list := range pesOf {
		timed := false
		for _, s := range list {
			timed = timed || s.hasPTS
		}
		if !timed {
			continue
		}
		isAudio := list[0].sid >= 0xC0 && list[0].sid <= 0xDF
		near := func(t int64) int {
			best, bd := -1, int64(1)<<62
			for i, s := range list {
				if d := absDiff33(s.pts, t); s.hasPTS && d < bd {
					best, bd = i, d
				}
			}
			return best
		}
		var from, to int
		if isAudio {
			from, to = near(startT), near(endT)
			if end == len(c.disp) {
				to = len(list)
			}
		} else {
			from, to = len(list), len(list)
			for i, s := range list {
				if s.hasPTS && diff33(s.pts, startT) >= 0 && i < from {
					from = i
				}
				if s.hasPTS && diff33(s.pts, endT) >= 0 && to == len(list) && i >= from {
					to = i
				}
			}
		}
		for i := from; i >= 0 && i < to && i < len(list); i++ {
			r := keepRange{list[i].pkt, scanTo}
			if i+1 < len(list) {
				r.to = list[i+1].pkt
			}
			keepPES[pid] = append(keepPES[pid], r)
			A = min(A, r.from)
			if i+1 < len(list) {
				Z = max(Z, r.to-1)
			}
		}
	}
	// 作り直した部分の前後に PCR を 1 つずつ含め、出力でもパケットの到着時刻が元と同じに決まるようにする
	if k := sort.Search(len(info.PCRPackets()), func(i int) bool { return info.PCRPackets()[i] > firstUsed }) - 1; k >= 0 {
		A = min(A, info.PCRPackets()[k])
	}
	if k := sort.Search(len(info.PCRPackets()), func(i int) bool { return info.PCRPackets()[i] > lastUsed }); k < len(info.PCRPackets()) {
		Z = max(Z, info.PCRPackets()[k])
	}
	if copyTo == info.Total && encTail == nil {
		Z = info.Total - 1
	}

	// 書き出す（連続性カウンタは PID ごとにつなげ直す。前の区間を書いてあれば、その続きの値から始める）
	var cc [8192]byte
	for pid := range cc {
		if v, ok := w.NextCC(pid); ok {
			cc[pid] = v
		}
	}
	emit := func(p []byte, idx int64, raw []byte) {
		pid := int(p[1]&0x1F)<<8 | int(p[2])
		q := append([]byte(nil), p[:188]...)
		if pid != 0x1FFF && q[3]&0x10 != 0 {
			q[3] = q[3]&0xF0 | cc[pid]&0x0F
			cc[pid]++
		} else if pid != 0x1FFF {
			q[3] = q[3]&0xF0 | (cc[pid]-1)&0x0F // ペイロードの無いパケットは、直前と同じ値
		}
		var full []byte
		if info.Hdr > 0 && raw != nil {
			full = append(append(full, raw[:info.Hdr]...), q...)
		} else if info.Hdr == 0 {
			full = q
		}
		w.Put(q, idx, full)
	}
	src, err := os.Open(info.Path)
	if err != nil {
		return nil, err
	}
	defer src.Close()
	psi, err := core.PSIPackets(info, src, A)
	if err != nil {
		return nil, err
	}
	w.StartSeg(A)
	for _, r := range psi {
		emit(r[info.Hdr:], A, r)
	}
	null := nullPacket()
	var started [8192]bool
	inRanges := func(rs [][2]int64, i int64) bool {
		for _, r := range rs {
			if i >= r[0] && i < r[1] {
				return true
			}
		}
		return false
	}
	pesIdx := map[int]int{}
	err = c.forPackets(f, A, Z+1, func(idx int64, p, raw []byte) error {
		pid := int(p[1]&0x1F)<<8 | int(p[2])
		switch {
		case pid == info.VideoPID:
			if d, ok := assign[idx]; ok {
				emit(d, idx, raw)
			} else if idx >= copyFrom && idx < copyTo && !inRanges(dropVideo, idx) {
				emit(p, idx, raw)
			} else if hasPCR(p) {
				emit(pcrOnly(p), idx, raw) // 映像を運ばなくなった位置でも、PCR は残す
			} else {
				emit(null, idx, raw)
			}
		case pid == 0 || pid == info.PMTPID || pid == info.PCRPID && p[3]&0x10 == 0:
			emit(p, idx, raw)
		case keepPES[pid] != nil:
			rs := keepPES[pid]
			k := pesIdx[pid]
			for k < len(rs) && idx >= rs[k].to {
				k++
			}
			pesIdx[pid] = k
			if k < len(rs) && idx >= rs[k].from {
				emit(p, idx, raw)
			}
		case pesOf[pid] != nil && hasTimed(pesOf[pid]):
			// 時刻のある PES で、区間に入るものが無い
		default:
			if !started[pid] && p[1]&0x40 != 0 {
				started[pid] = true
			}
			if started[pid] || p[3]&0x10 == 0 {
				emit(p, idx, raw)
			}
		}
		if err := w.FlushIfLarge(); err != nil {
			return err
		}
		if c.ctx.Err() != nil {
			return core.ErrCancel
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	res := c.result
	return &res, nil
}

// pesStart は、映像以外の PES の始まり。
type pesStart struct {
	pkt    int64
	pts    int64
	hasPTS bool
	sid    byte
}

func hasTimed(list []pesStart) bool {
	for _, s := range list {
		if s.hasPTS {
			return true
		}
	}
	return false
}

// forPackets は、パケット [from, to) を、188 バイトの TS パケットと元の形式のパケット（raw）として順に渡す。
func (c *smartCut) forPackets(f *os.File, from, to int64, fn func(idx int64, p, raw []byte) error) error {
	info := c.info
	buf := make([]byte, core.ChunkPackets*info.PSize)
	for cur := from; cur < to; {
		n := min(int64(core.ChunkPackets), to-cur)
		rn, err := f.ReadAt(buf[:n*int64(info.PSize)], info.Origin+cur*int64(info.PSize))
		np := int64(rn / info.PSize)
		for k := int64(0); k < np; k++ {
			raw := buf[int(k)*info.PSize : int(k+1)*info.PSize]
			p := raw[info.Hdr : info.Hdr+188]
			if p[0] != core.SyncByte {
				continue
			}
			if err := fn(cur+k, p, raw); err != nil {
				return err
			}
		}
		cur += np
		if err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
		if np == 0 {
			return nil
		}
	}
	return nil
}

// packetize は、絵ごとに PES を作り、188 バイトの TS パケット（連続性カウンタは後で付ける）に分ける。
func packetize(items []smartItem, pid int) [][][]byte {
	out := make([][][]byte, len(items))
	for k, it := range items {
		hdr := []byte{0, 0, 1, 0xE0, 0, 0, 0x84, 0x80, 5}
		if it.hasDTS {
			hdr[7], hdr[8] = 0xC0, 10
			hdr = append(hdr, tsBytes(0x30, it.pts)...)
			hdr = append(hdr, tsBytes(0x10, it.dts)...)
		} else {
			hdr = append(hdr, tsBytes(0x20, it.pts)...)
		}
		data := append(hdr, it.es...)
		for first := true; len(data) > 0; first = false {
			n := min(184, len(data))
			p := make([]byte, 0, 188)
			b1 := byte(0)
			if first {
				b1 = 0x40
			}
			p = append(p, 0x47, b1|byte(pid>>8&0x1F), byte(pid), 0x10)
			if n < 184 {
				af := 183 - n
				p[3] = 0x30
				p = append(p, byte(af))
				if af > 0 {
					p = append(p, 0x00)
					for i := 1; i < af; i++ {
						p = append(p, 0xFF)
					}
				}
			}
			p = append(p, data[:n]...)
			data = data[n:]
			out[k] = append(out[k], p)
		}
	}
	return out
}

func tsBytes(prefix byte, v int64) []byte {
	v &= core.PTS33 - 1
	return []byte{prefix | byte(v>>29&0x0E) | 1, byte(v >> 22), byte(v>>14&0xFE) | 1, byte(v >> 7), byte(v<<1) | 1}
}

func nullPacket() []byte {
	p := make([]byte, 188)
	p[0], p[1], p[2], p[3] = 0x47, 0x1F, 0xFF, 0x10
	for i := 4; i < 188; i++ {
		p[i] = 0xFF
	}
	return p
}

// diff33 は 33 ビットの時刻 a - b（巻き戻りを考えた符号付きの差）。
func diff33(a, b int64) int64 {
	d := (a - b) % core.PTS33
	if d >= core.PTS33/2 {
		d -= core.PTS33
	} else if d < -core.PTS33/2 {
		d += core.PTS33
	}
	return d
}

func absDiff33(a, b int64) int64 {
	d := diff33(a, b)
	if d < 0 {
		return -d
	}
	return d
}

// deadlineMargin は、絵のデータが DTS より前に届き終わるよう見込む余裕（27MHz。1 ミリ秒）。
const deadlineMargin = 27000

// qSteps は、試す量子化の細かさの順番（細かい＝高画質から）。
func qSteps(from int) []int {
	var out []int
	for _, q := range []int{2, 3, 4, 5, 6, 7, 8, 10, 12, 14, 16, 18, 20, 23, 26, 28} {
		if q >= from {
			out = append(out, q)
		}
	}
	return out
}

// placeBackward は、絵を後ろから、各絵の DTS までに届く一番遅い位置（slots の中）に詰める。
// 返す値は、パケット番号 → 書き出す TS パケットと、使った最初の位置。
func (c *smartCut) placeBackward(items []smartItem, slots []int64) (map[int64][]byte, int64, error) {
	pk := packetize(items, c.info.VideoPID)
	as := map[int64][]byte{}
	ptr := len(slots) - 1
	for k := len(items) - 1; k >= 0; k-- {
		dl := items[k].dts*300 - deadlineMargin
		for ptr >= 0 && c.ats.At(slots[ptr]) > dl {
			ptr--
		}
		n := len(pk[k])
		if ptr-n+1 < 0 {
			return nil, 0, fmt.Errorf("smartcut: 作り直した部分が、元の映像の位置に収まりません（%d 枚目）", k)
		}
		for i := 0; i < n; i++ {
			as[slots[ptr-n+1+i]] = pk[k][i]
		}
		ptr -= n
	}
	if len(as) == 0 {
		return as, 0, nil
	}
	return as, slots[ptr+1], nil
}

// simulateVBV は、パケット from から、作り直した絵がすべて取り除かれる時刻 until までの、
// デコーダのバッファの最大量（バイト）を返す。as は作り直した絵のパケット、copied は元のまま書き出すパケット。
func (c *smartCut) simulateVBV(slots []int64, slotBytes map[int64]int, as map[int64][]byte, copied func(int64) bool, from, until int64) int {
	type pic struct {
		dts   int64
		bytes int
	}
	var pending []pic // 取り除く前の絵（DTS の順に並ぶとは限らないので、毎回探す）
	occ, maxOcc := 0, 0
	curKey := int64(-1)
	cur := -1
	for _, s := range slots {
		if s < from {
			continue
		}
		t := c.ats.At(s)
		if t > until {
			break
		}
		// 取り除く
		kept := pending[:0]
		for _, p := range pending {
			if p.dts*300 <= t && p.bytes >= 0 {
				occ -= p.bytes
			} else {
				kept = append(kept, p)
			}
		}
		pending = kept
		cur = -1
		var n int
		var dts int64
		if d, ok := as[s]; ok {
			n = len(core.PayloadOf(d, 0))
			if d[1]&0x40 != 0 {
				pl := core.PayloadOf(d, 0)
				pts, dt, _, hasDTS, _ := parsePESTimes(pl)
				dts = pts
				if hasDTS {
					dts = dt
				}
				curKey = c.unwrapNear(dts)
			}
			dts = curKey
		} else if copied(s) {
			n = slotBytes[s]
			k := sort.Search(len(c.pics), func(i int) bool { return c.pics[i].Pkt > s }) - 1
			if k < 0 {
				continue
			}
			dts = c.pics[k].DTS
		} else {
			continue
		}
		for i := range pending {
			if pending[i].dts == dts {
				cur = i
			}
		}
		if cur < 0 {
			pending = append(pending, pic{dts, 0})
			cur = len(pending) - 1
		}
		pending[cur].bytes += n
		occ += n
		maxOcc = max(maxOcc, occ)
	}
	return maxOcc
}

// unwrapNear は、33 ビットの時刻を、元の絵の（巻き戻りを展開した）時刻の並びに合わせる。
func (c *smartCut) unwrapNear(v int64) int64 {
	ref := c.pics[len(c.pics)/2].DTS
	return ref + diff33(v, ref)
}

func countRebuilt(items []smartItem) int {
	n := 0
	for _, it := range items {
		if it.rebuilt {
			n++
		}
	}
	return n
}

// hasPCR は、TS パケットが PCR を運んでいるか。
func hasPCR(p []byte) bool {
	return p[3]&0x20 != 0 && p[4] >= 7 && p[5]&0x10 != 0
}

// pcrOnly は、PCR だけを運ぶ（ペイロードの無い）パケットを作る。
func pcrOnly(p []byte) []byte {
	q := make([]byte, 188)
	q[0], q[1], q[2] = 0x47, p[1]&0x1F, p[2]
	q[3] = 0x20 | p[3]&0x0F // adaptation field のみ。連続性カウンタは進めない
	q[4] = 183
	q[5] = 0x10 // PCR_flag
	copy(q[6:12], p[6:12])
	for i := 12; i < 188; i++ {
		q[i] = 0xFF
	}
	return q
}

// KeyAtOrBefore は、表示の番号 d 以前で最も近いキーフレームの番号（無ければ 0）。
func (f *Frames) KeyAtOrBefore(d int) int {
	for k := min(d, len(f.Disp)-1); k >= 0; k-- {
		if f.Disp[k].Type == 'I' {
			return k
		}
	}
	return 0
}

// KeyAtOrAfter は、表示の番号 d 以降で最も近いキーフレームの番号（無ければ末尾 Len()）。
func (f *Frames) KeyAtOrAfter(d int) int {
	for k := max(d, 0); k < len(f.Disp); k++ {
		if f.Disp[k].Type == 'I' {
			return k
		}
	}
	return len(f.Disp)
}

// RebuildEstimate は、区間 [s, e) をスマートカットしたときに作り直すフレームのおおよその数。
// 仕様: docs/spec/smart-cut.md#ずれと作り直す範囲の表示
func (f *Frames) RebuildEstimate(s, e int) int {
	s = max(s, f.first)
	if s >= e || (f.IsKey(s) && f.IsKey(e)) {
		return 0
	}
	if f.h264 { // H.264: 先頭は次の IDR まで、末尾は直前の IDR から作り直す（runH264 と同じ）
		k := s
		if !f.IsKey(s) {
			k = f.KeyAtOrAfter(s)
		}
		l := e
		if e < len(f.Disp) && !f.IsKey(e) {
			l = f.KeyAtOrBefore(e - 1)
		}
		if k >= e || l < k {
			return e - s
		}
		return (k - s) + (e - l)
	}
	k := f.KeyAtOrAfter(s)
	if !f.IsKey(s) && (k >= e || k-s < 3) {
		if k2 := f.KeyAtOrAfter(k + 1); k2 < e || k >= e {
			k = k2
		}
	}
	if k >= e {
		return e - s // 区間の中にキーフレームが無ければ、全体を作り直す
	}
	n := 0
	if !f.IsKey(s) {
		n += k - s
	}
	if e < len(f.Disp) && !f.IsKey(e) {
		for d := e - 1; d >= k; d-- {
			if t := f.Disp[d].Type; t == 'I' || t == 'P' {
				n += e - 1 - d
				break
			}
		}
	}
	return n
}
