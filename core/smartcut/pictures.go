package smartcut

// 映像の絵（フレーム）ごとの一覧。スマートカットで、キーフレーム以外の位置を扱うために使う。
// 仕様: docs/spec/smart-cut.md#書き出しの結果

import (
	"errors"
	"github.com/yuki-untitled/kittoku/core"
	"io"
	"os"
	"sort"
)

// Picture は、映像の PES 1 つ（地デジの MPEG-2 や AVCHD の H.264 では絵 1 枚）。
type Picture struct {
	Coded    int   // 符号化の順番（ファイルの中の順番）
	Pkt      int64 // PES が始まるパケットの番号
	PTS, DTS int64 // 90kHz。巻き戻りを展開した値。DTS が無ければ PTS と同じ
	// Type は 'I' 'P' 'B'（分からなければ 0）。'I' はキーフレーム（そこから先が、前の絵を参照せずにデコードできる絵）。
	// H.264 では IDR だけを 'I' にする（IDR でない I は、後ろの絵が前の GOP を参照しうるので 'P' と同じに扱う）
	Type byte
	TRef int // temporal_reference（MPEG-2）
}

// Pictures は、映像の PES をすべて読み、符号化の順番で返す。
// 1 つの PES に絵が 1 枚ずつ入っていて、どれにも PTS がある映像（地デジの MPEG-2、AVCHD の H.264 など）を前提にする。
func Pictures(info *core.TSInfo) ([]Picture, error) {
	if info.VideoType != core.VTMPEG2 && info.VideoType != core.VTH264 {
		return nil, errors.New("pictures: MPEG-2 / H.264 only")
	}
	f, err := os.Open(info.Path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	psize, hdr := info.PSize, info.Hdr
	var out []Picture
	var off, last int64
	haveLast := false
	unwrap := func(v int64) int64 {
		if haveLast && v+off < last-(1<<32) {
			off += 1 << 33
		}
		u := v + off
		last, haveLast = u, true
		return u
	}
	curPkt := int64(-1)
	var cur []byte
	finalize := func() {
		if curPkt < 0 {
			return
		}
		pts, dts, hasPTS, hasDTS, es := parsePESTimes(cur)
		if hasPTS {
			p := Picture{Coded: len(out), Pkt: curPkt}
			p.PTS = unwrap(pts)
			p.DTS = p.PTS
			if hasDTS {
				d := dts + off
				// DTS は PTS より少し前。巻き戻りの境目をまたいだときに合わせる
				if d > p.PTS+(1<<32) {
					d -= 1 << 33
				} else if d < p.PTS-(1<<32) {
					d += 1 << 33
				}
				p.DTS = d
			}
			if info.VideoType == core.VTH264 {
				p.Type = h264PicType(es)
			} else if ph := findPictureHeader(es); ph != nil {
				p.TRef = int(ph[0])<<2 | int(ph[1]>>6)
				p.Type = " IPB"[ph[1]>>3&7]
			}
			out = append(out, p)
		}
		curPkt = -1
	}
	buf := make([]byte, core.ChunkPackets*psize)
	f.Seek(info.Origin, io.SeekStart)
	var done int64
	for done < info.Total {
		n, _ := io.ReadFull(f, buf)
		cnt := n / psize
		if cnt == 0 {
			break
		}
		for i := 0; i < cnt; i++ {
			o := i*psize + hdr
			if buf[o] != core.SyncByte || int(buf[o+1]&0x1F)<<8|int(buf[o+2]) != info.VideoPID {
				continue
			}
			pl := core.PayloadOf(buf, o)
			if buf[o+1]&0x40 != 0 {
				finalize()
				curPkt = done + int64(i)
				cur = append(cur[:0], pl...)
			} else if curPkt >= 0 && len(cur) < core.PESScanLimit {
				cur = append(cur, pl...)
			}
		}
		done += int64(cnt)
	}
	finalize()
	return out, nil
}

// DisplayOrder は、絵を表示の順番（PTS の順）に並べ替えたコピーを返す。
func DisplayOrder(ps []Picture) []Picture {
	d := append([]Picture(nil), ps...)
	sort.SliceStable(d, func(i, j int) bool { return d[i].PTS < d[j].PTS })
	return d
}

func parsePESTimes(d []byte) (pts, dts int64, hasPTS, hasDTS bool, es []byte) {
	if len(d) < 9 || d[0] != 0 || d[1] != 0 || d[2] != 1 {
		return
	}
	flags, hl := d[7], int(d[8])
	rd := func(p []byte) int64 {
		return int64(p[0]>>1&7)<<30 | int64(p[1])<<22 | int64(p[2]>>1)<<15 | int64(p[3])<<7 | int64(p[4]>>1)
	}
	if flags&0x80 != 0 && len(d) >= 14 {
		pts, hasPTS = rd(d[9:14]), true
	}
	if flags&0xC0 == 0xC0 && len(d) >= 19 {
		dts, hasDTS = rd(d[14:19]), true
	}
	if 9+hl <= len(d) {
		es = d[9+hl:]
	}
	return
}

// findPictureHeader は、MPEG-2 の ES から最初の picture_header の中身（start code の直後）を返す。
func findPictureHeader(es []byte) []byte {
	for i := 0; i+5 < len(es); i++ {
		if es[i] == 0 && es[i+1] == 0 && es[i+2] == 1 && es[i+3] == 0 {
			return es[i+4:]
		}
	}
	return nil
}

// readES は、パケット [from, to) の映像の ES を、PES ヘッダを除いてつなげて返す。
func readES(info *core.TSInfo, from, to int64) ([]byte, error) {
	f, err := os.Open(info.Path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	raw := make([]byte, (to-from)*int64(info.PSize))
	n, err := f.ReadAt(raw, info.Origin+from*int64(info.PSize))
	if n == 0 && err != nil {
		return nil, err
	}
	var es []byte
	for o := info.Hdr; o+188 <= n; o += info.PSize {
		if raw[o] != core.SyncByte || int(raw[o+1]&0x1F)<<8|int(raw[o+2]) != info.VideoPID {
			continue
		}
		pl := core.PayloadOf(raw, o)
		if raw[o+1]&0x40 != 0 && len(pl) >= 9 {
			pl = pl[9+int(pl[8]):]
		}
		es = append(es, pl...)
	}
	return es, nil
}
