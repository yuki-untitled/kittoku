package smartcut

// MPEG-2 映像の ES（エレメンタリストリーム）を扱う道具。スマートカットで、作り直した絵を元の流れにつなぐのに使う。
// 仕様: docs/spec/smart-cut.md#書き出しの結果

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
)

// zigzag[k] は、ジグザグ順の k 番目の係数の、ラスター順（左上から行ごと）の位置。
var zigzag = [64]int{
	0, 1, 8, 16, 9, 2, 3, 10, 17, 24, 32, 25, 18, 11, 4, 5,
	12, 19, 26, 33, 40, 48, 41, 34, 27, 20, 13, 6, 7, 14, 21, 28,
	35, 42, 49, 56, 57, 50, 43, 36, 29, 22, 15, 23, 30, 37, 44, 51,
	58, 59, 52, 45, 38, 31, 39, 46, 53, 60, 61, 54, 47, 55, 62, 63,
}

// m2vSeq は sequence_header と、その直後の拡張（sequence_extension など）。
type m2vSeq struct {
	Raw             []byte // start code から、次の拡張でない start code の直前まで
	Width, Height   int
	AspectCode      int
	FrameRateCode   int
	Intra, NonIntra [64]int // ラスター順。読み込まれていなければ標準の値
	LoadIntra       bool
	LoadNonIntra    bool
	ProgressiveSeq  bool
	VBVBufferBits   int
}

// 標準の intra マトリクス（ラスター順）。
var defaultIntra = [64]int{
	8, 16, 19, 22, 26, 27, 29, 34, 16, 16, 22, 24, 27, 29, 34, 37,
	19, 22, 26, 27, 29, 34, 34, 38, 22, 22, 26, 27, 29, 34, 37, 40,
	22, 26, 27, 29, 32, 35, 40, 48, 26, 27, 29, 32, 35, 40, 48, 58,
	26, 27, 29, 34, 38, 46, 56, 69, 27, 29, 35, 38, 46, 56, 69, 83,
}

type bitReader struct {
	b []byte
	p int
}

func (r *bitReader) u(n int) int {
	v := 0
	for i := 0; i < n; i++ {
		if r.p>>3 >= len(r.b) {
			return v << (n - i)
		}
		v = v<<1 | int(r.b[r.p>>3]>>(7-r.p&7)&1)
		r.p++
	}
	return v
}

// nextStartCode は、i 以降で最初の 00 00 01 の位置を返す。無ければ -1。
func nextStartCode(b []byte, i int) int {
	if i < 0 {
		i = 0
	}
	if k := bytes.Index(b[i:], []byte{0, 0, 1}); k >= 0 {
		return i + k
	}
	return -1
}

// parseSeq は、ES の最初の sequence_header を読む。
func parseSeq(es []byte) (*m2vSeq, error) {
	i := bytes.Index(es, []byte{0, 0, 1, 0xB3})
	if i < 0 {
		return nil, errors.New("sequence_header が見つかりません")
	}
	s := &m2vSeq{Intra: defaultIntra}
	for k := range s.NonIntra {
		s.NonIntra[k] = 16
	}
	r := &bitReader{b: es[i+4:]}
	s.Width, s.Height = r.u(12), r.u(12)
	s.AspectCode, s.FrameRateCode = r.u(4), r.u(4)
	r.u(18) // bit_rate
	r.u(1)
	s.VBVBufferBits = r.u(10) * 16 * 1024
	r.u(1)
	if s.LoadIntra = r.u(1) == 1; s.LoadIntra {
		for k := 0; k < 64; k++ {
			s.Intra[zigzag[k]] = r.u(8)
		}
	}
	if s.LoadNonIntra = r.u(1) == 1; s.LoadNonIntra {
		for k := 0; k < 64; k++ {
			s.NonIntra[zigzag[k]] = r.u(8)
		}
	}
	// 拡張（00 00 01 B5）と user_data（B2）が続く間を含める
	end := nextStartCode(es, i+4)
	for end >= 0 && end+3 < len(es) && (es[end+3] == 0xB5 || es[end+3] == 0xB2) {
		if es[end+3] == 0xB5 && es[end+4]>>4 == 1 { // sequence_extension
			s.ProgressiveSeq = es[end+5]&0x08 != 0
		}
		end = nextStartCode(es, end+4)
	}
	if end < 0 {
		end = len(es)
	}
	s.Raw = append([]byte(nil), es[i:end]...)
	return s, nil
}

// matrixArg は、ffmpeg の -intra_matrix / -inter_matrix に渡す形（ラスター順、カンマ区切り）。
func matrixArg(m [64]int) string {
	var sb strings.Builder
	for k, v := range m {
		if k > 0 {
			sb.WriteByte(',')
		}
		fmt.Fprint(&sb, v)
	}
	return sb.String()
}

// m2vPicture は ES の中の絵 1 枚（picture_header から、次の絵・sequence_header・GOP ヘッダ・終わりの直前まで）。
type m2vPicture struct {
	Data []byte
	Type byte
	TRef int
}

// splitPictures は ES を絵ごとに切り分ける。sequence_header・GOP ヘッダ・sequence_end は捨てる。
func splitPictures(es []byte) []m2vPicture {
	var out []m2vPicture
	start := -1
	flush := func(end int) {
		if start >= 0 {
			d := append([]byte(nil), es[start:end]...)
			out = append(out, m2vPicture{Data: d, Type: " IPB"[d[5]>>3&7], TRef: int(d[4])<<2 | int(d[5]>>6)})
			start = -1
		}
	}
	for i := nextStartCode(es, 0); i >= 0 && i+3 < len(es); i = nextStartCode(es, i+3) {
		switch c := es[i+3]; {
		case c == 0x00:
			flush(i)
			start = i
		case c == 0xB3 || c == 0xB8 || c == 0xB7:
			flush(i)
		}
	}
	flush(len(es))
	return out
}

// setTRef は絵の temporal_reference を書き換え、vbv_delay を「指定なし」（0xFFFF）にする。
func setTRef(pic []byte, tref int) {
	pic[4] = byte(tref >> 2)
	pic[5] = pic[5]&0x3F | byte(tref&3)<<6
	// vbv_delay は picture_coding_type（3 ビット）の直後の 16 ビット: pic[5] の下位 3 ビット・pic[6]・pic[7] の上位 5 ビット
	pic[5] |= 0x07
	pic[6] = 0xFF
	pic[7] |= 0xF8
}

// gopHeader は、閉じた GOP（前の GOP を参照しない）の group_of_pictures_header を作る。
func gopHeader(closed bool) []byte {
	// time_code は 0（drop_frame_flag 0、marker 1）。closed_gop・broken_link・5 ビットの 0
	h := []byte{0, 0, 1, 0xB8, 0x00, 0x08, 0x00, 0x00}
	if closed {
		h[7] |= 0x40
	}
	return h
}

// m2vPicExt は picture_coding_extension のうち、作り直すときに元とそろえる値。
type m2vPicExt struct {
	DCPrec   int
	TFF      bool
	QScale   bool // q_scale_type（非線形量子化）
	IntraVLC bool
	AltScan  bool
}

// parsePicExt は、ES の最初の picture_coding_extension を読む。
func parsePicExt(es []byte) (m2vPicExt, bool) {
	for i := nextStartCode(es, 0); i >= 0 && i+8 < len(es); i = nextStartCode(es, i+3) {
		if es[i+3] != 0xB5 || es[i+4]>>4 != 8 {
			continue
		}
		r := &bitReader{b: es[i+4:]}
		r.u(4)  // extension_start_code_identifier
		r.u(16) // f_code ×4
		var x m2vPicExt
		x.DCPrec = r.u(2)
		r.u(2) // picture_structure
		x.TFF = r.u(1) == 1
		r.u(1) // frame_pred_frame_dct
		r.u(1) // concealment_motion_vectors
		x.QScale = r.u(1) == 1
		x.IntraVLC = r.u(1) == 1
		x.AltScan = r.u(1) == 1
		return x, true
	}
	return m2vPicExt{}, false
}
