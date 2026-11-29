package core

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

const pts33 = int64(1) << 33

type smartItem struct {
	es       []byte
	pts, dts int64
	hasDTS   bool
	rebuilt  bool // 作り直した絵（false は元の絵を詰め直しただけ）
}

type smartCut struct {
	ctx      context.Context
	info     *TSInfo
	pics     []Picture // 符号化の順番
	disp     []Picture // 表示の順番
	dispOf   []int     // 符号化の番号 → 表示の番号
	frameDur int64
	seq      *m2vSeq
	ext      m2vPicExt
	opt      SmartOptions
	ats      *atsTable
	src      string // デコード用に切り出した TS（ffmpeg に渡す）
	srcBase  int64  // src の先頭のパケット番号
	result   SmartResult
}

// SmartExportMPEG2 は、表示の順番で [start, end) の絵を outPath（188 バイトの TS）に書き出す。
// pics は Pictures(info) の結果。
func SmartExportMPEG2(ctx context.Context, info *TSInfo, pics []Picture, start, end int, outPath string, opt SmartOptions) (*SmartResult, error) {
	if info.VideoType != vtMPEG2 {
		return nil, errors.New("smartcut: MPEG-2 only")
	}
	if info.PCRPID == info.VideoPID {
		return nil, errors.New("smartcut: PCR が映像と同じ PID の録画には、まだ対応していません")
	}
	if start < 0 || end > len(pics) || start >= end {
		return nil, i18n.Err("err.nothing_to_export")
	}
	if opt.Q <= 0 {
		opt.Q = 2
	}
	c := &smartCut{ctx: ctx, info: info, pics: pics, opt: opt, ats: newATS(info)}
	c.disp = DisplayOrder(pics)
	c.dispOf = make([]int, len(pics))
	for d, p := range c.disp {
		c.dispOf[p.Coded] = d
	}
	var diffs []int64
	for i := 1; i < len(c.disp) && i < 200; i++ {
		diffs = append(diffs, c.disp[i].PTS-c.disp[i-1].PTS)
	}
	sort.Slice(diffs, func(a, b int) bool { return diffs[a] < diffs[b] })
	if len(diffs) == 0 {
		return nil, errors.New("smartcut: 絵が少なすぎます")
	}
	c.frameDur = diffs[len(diffs)/2]

	// 両端がキーフレームなら、無劣化カットとまったく同じにする（受入基準 7）
	if c.disp[start].Type == 'I' && (end == len(c.disp) || c.disp[end].Type == 'I') {
		to := info.Total
		if end < len(c.disp) {
			to = c.disp[end].Pkt
		}
		if _, err := Export(info, [][2]int64{{c.disp[start].Pkt, to}}, outPath, 0, nil, nil); err != nil {
			return nil, err
		}
		return &SmartResult{Lossless: true}, nil
	}
	return c.run(start, end, outPath)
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

func (c *smartCut) run(start, end int, outPath string) (*SmartResult, error) {
	if c.opt.TempDir == "" {
		dir, err := os.MkdirTemp("", "kittoku-smart-")
		if err != nil {
			return nil, err
		}
		defer os.RemoveAll(dir)
		c.opt.TempDir = dir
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
	return c.write(outPath, start, end, encHead, encTail, headSlotsTo, copyFrom, copyTo, tailSlotsFrom, dropVideo)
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
	if _, err := Export(c.info, [][2]int64{{c.srcBase, to}}, c.src, 0, nil, nil); err != nil {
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
		if c.seq, err = parseSeq(es); err != nil {
			return err
		}
		var ok bool
		if c.ext, ok = parsePicExt(es); !ok {
			return errors.New("smartcut: picture_coding_extension が見つかりません")
		}
		return nil
	}
	return errors.New("smartcut: 範囲に I フレームがありません")
}

func (c *smartCut) job(from, to int, forceI []int, bf, q int) *encodeJob {
	return &encodeJob{FFmpeg: c.opt.FFmpeg, Src: c.src, FromPTS: c.disp[from].PTS % pts33, ToPTS: c.disp[to].PTS % pts33,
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
func (c *smartCut) write(outPath string, start, end int, encHead, encTail func(q int) ([]smartItem, error),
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
	pesOf := map[int][]pesStart{}
	if err := c.forPackets(f, scanFrom, scanTo, func(idx int64, p []byte) error {
		pid := int(p[1]&0x1F)<<8 | int(p[2])
		if pid == info.VideoPID {
			videoSlots = append(videoSlots, idx)
			slotBytes[idx] = len(payloadOf(p, 0))
			return nil
		}
		if p[1]&0x40 != 0 && pid != 0 && pid != info.PMTPID {
			pl := payloadOf(p, 0)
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
	// 機械による時刻の補間の差を見込んで、バッファは上限の 95% までにする
	vbvLimit := c.seq.VBVBufferBits / 8 * 95 / 100
	assign := map[int64][]byte{}
	firstUsed, lastUsed := copyFrom, copyTo-1

	// 先頭の部分: 後ろから、各絵の DTS に間に合う一番遅い位置へ詰め、バッファがあふれなければ採用する。
	// あふれる・収まらないときは、量子化を粗くして作り直す。仕様: docs/spec/smart-cut.md#書き出しの結果
	if encHead != nil {
		var slots []int64
		for _, s := range videoSlots {
			if s < headSlotsTo {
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
			if occ := c.simulateVBV(videoSlots, slotBytes, as, copied, first, maxDTS*300); occ > vbvLimit {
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
			if s >= tailSlotsFrom {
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
				if videoSlots[i] < tailSlotsFrom && c.ats.at(videoSlots[i]) < c.ats.at(tailSlotsFrom)-2*27000000 {
					warm = videoSlots[i]
					break
				}
			}
			warm = max(warm, firstUsed)
			if occ := c.simulateVBV(videoSlots, slotBytes, as, copied, warm, maxDTS*300); occ > vbvLimit {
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
	if k := sort.Search(len(info.pcrPkt), func(i int) bool { return info.pcrPkt[i] > firstUsed }) - 1; k >= 0 {
		A = min(A, info.pcrPkt[k])
	}
	if k := sort.Search(len(info.pcrPkt), func(i int) bool { return info.pcrPkt[i] > lastUsed }); k < len(info.pcrPkt) {
		Z = max(Z, info.pcrPkt[k])
	}
	if copyTo == info.Total && encTail == nil {
		Z = info.Total - 1
	}

	// 書き出す
	tmp := outPath + ".part"
	dst, err := os.Create(tmp)
	if err != nil {
		return nil, err
	}
	fail := func(err error) (*SmartResult, error) {
		dst.Close()
		os.Remove(tmp)
		return nil, err
	}
	var cc [8192]byte
	var ob []byte
	emit := func(p []byte) {
		pid := int(p[1]&0x1F)<<8 | int(p[2])
		q := append([]byte(nil), p[:188]...)
		if pid != 0x1FFF && q[3]&0x10 != 0 {
			q[3] = q[3]&0xF0 | cc[pid]&0x0F
			cc[pid]++
		}
		ob = append(ob, q...)
	}
	src, err := os.Open(info.Path)
	if err != nil {
		return fail(err)
	}
	defer src.Close()
	psi, err := psiPackets(info, src, A)
	if err != nil {
		return fail(err)
	}
	for _, r := range psi {
		emit(r[info.Hdr:])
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
	err = c.forPackets(f, A, Z+1, func(idx int64, p []byte) error {
		pid := int(p[1]&0x1F)<<8 | int(p[2])
		switch {
		case pid == info.VideoPID:
			if d, ok := assign[idx]; ok {
				emit(d)
			} else if idx >= copyFrom && idx < copyTo && !inRanges(dropVideo, idx) {
				emit(p)
			} else {
				emit(null)
			}
		case pid == 0 || pid == info.PMTPID || pid == info.PCRPID && p[3]&0x10 == 0:
			emit(p)
		case keepPES[pid] != nil:
			rs := keepPES[pid]
			k := pesIdx[pid]
			for k < len(rs) && idx >= rs[k].to {
				k++
			}
			pesIdx[pid] = k
			if k < len(rs) && idx >= rs[k].from {
				emit(p)
			}
		case pesOf[pid] != nil && hasTimed(pesOf[pid]):
			// 時刻のある PES で、区間に入るものが無い
		default:
			if !started[pid] && p[1]&0x40 != 0 {
				started[pid] = true
			}
			if started[pid] || p[3]&0x10 == 0 {
				emit(p)
			}
		}
		if len(ob) > 4<<20 {
			if _, err := dst.Write(ob); err != nil {
				return err
			}
			ob = ob[:0]
		}
		if c.ctx.Err() != nil {
			return ErrCancel
		}
		return nil
	})
	if err != nil {
		return fail(err)
	}
	if _, err := dst.Write(ob); err != nil {
		return fail(err)
	}
	if err := dst.Close(); err != nil {
		os.Remove(tmp)
		return nil, err
	}
	if err := os.Rename(tmp, outPath); err != nil {
		os.Remove(tmp)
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

// forPackets は、パケット [from, to) を 188 バイトの TS パケットとして順に渡す。
func (c *smartCut) forPackets(f *os.File, from, to int64, fn func(idx int64, p []byte) error) error {
	info := c.info
	buf := make([]byte, chunkPackets*info.PSize)
	for cur := from; cur < to; {
		n := min(int64(chunkPackets), to-cur)
		rn, err := f.ReadAt(buf[:n*int64(info.PSize)], info.Origin+cur*int64(info.PSize))
		np := int64(rn / info.PSize)
		for k := int64(0); k < np; k++ {
			p := buf[int(k)*info.PSize+info.Hdr : int(k)*info.PSize+info.Hdr+188]
			if p[0] != syncByte {
				continue
			}
			if err := fn(cur+k, p); err != nil {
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
	v &= pts33 - 1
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
	d := (a - b) % pts33
	if d >= pts33/2 {
		d -= pts33
	} else if d < -pts33/2 {
		d += pts33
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
		for ptr >= 0 && c.ats.at(slots[ptr]) > dl {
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
		t := c.ats.at(s)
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
			n = len(payloadOf(d, 0))
			if d[1]&0x40 != 0 {
				pl := payloadOf(d, 0)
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
