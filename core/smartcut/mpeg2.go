package smartcut

// MPEG-2（地デジ）のスマートカットで、端の部分を作り直す処理（先頭・末尾・短い区間）。
// 共通の計画と書き出しは smartcut.go、H.264 は h264.go。
// 仕様: docs/spec/smart-cut.md#書き出しの結果

import (
	"fmt"

	"github.com/yuki-untitled/kittoku/core"
)

// leadingBs は、符号化の番号 ci の I の直後に続く、表示が I より前の B の数。
func (c *smartCut) leadingBs(ci int) int {
	n := 0
	for k := ci + 1; k < len(c.pics) && c.pics[k].Type == 'B' && c.pics[k].PTS < c.pics[ci].PTS; k++ {
		n++
	}
	return n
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
