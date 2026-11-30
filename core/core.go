// Package core は TS / M2TS の解析と無劣化カットを行う（OS 共通）。
// 仕様: docs/spec/ts-input.md
// 仕様: docs/spec/cut-export.md
package core

import (
	"bytes"
	"errors"
	"fmt"
	"github.com/yuki-untitled/kittoku/i18n"
	"io"
	"os"
	"sort"
)

const (
	SyncByte     = 0x47
	ChunkPackets = 16384
	PESScanLimit = 6144
	VTMPEG1      = 0x01
	VTMPEG2      = 0x02
	VTH264       = 0x1B
	VTHEVC       = 0x24
)

var ErrCancel = errors.New("cancel")

// Version は kittoku のバージョン。プロジェクトファイルに記録し、配布パッケージを作るときに
// -ldflags "-X github.com/yuki-untitled/kittoku/core.Version=…" で入れる。
var Version = "0.1.0-dev"

// PTS33 は、PTS（33 ビット）が一周する値。PTS を比べるときは、この値で割った余りを使う。
const PTS33 = int64(1) << 33

// TimeRange は、時刻（秒。キーフレームの時刻と同じ基準）の区間 [Start, End)。
type TimeRange struct{ Start, End float64 }

type KF struct {
	Pkt int64
	T   float64
}

type psiEnt struct {
	idx  int64
	pusi bool
	cc   uint8
}

type TSInfo struct {
	Path      string
	PSize     int
	Hdr       int
	Origin    int64
	Total     int64
	VideoPID  int
	VideoType byte
	PMTPID    int
	PCRPID    int // PCR を運ぶ PID（映像と同じこともある）
	Keyframes []KF
	Duration  float64
	FirstPTS  int64 // 映像の最初の PTS（90kHz の生の値）。時刻 0 の位置
	Scrambled bool
	psi       map[int][]psiEnt
	pcrPkt    []int64 // PCRを含むパケット番号
	pcrVal    []int64 // 対応するPCR(27MHz, 巻き戻し展開済み・単調非減少)
}

// PCRPackets は、PCR を含むパケットの番号（昇順）。スマートカットが、作り直した区間の時刻をつなぐのに使う。
func (i *TSInfo) PCRPackets() []int64 { return i.pcrPkt }

func (i *TSInfo) CodecName() string {
	switch i.VideoType {
	case VTMPEG1:
		return "MPEG-1"
	case VTMPEG2:
		return "MPEG-2"
	case VTH264:
		return "H.264"
	case VTHEVC:
		return "HEVC"
	}
	return "?"
}

// Boundaries: キーフレーム + ファイル末尾
func (i *TSInfo) Boundaries() []KF {
	b := make([]KF, len(i.Keyframes), len(i.Keyframes)+1)
	copy(b, i.Keyframes)
	if len(b) == 0 || b[len(b)-1].Pkt < i.Total {
		t := i.Duration
		if len(b) > 0 && b[len(b)-1].T > t {
			t = b[len(b)-1].T
		}
		b = append(b, KF{i.Total, t})
	}
	return b
}

// 仕様: docs/spec/ts-input.md#対応する入力
func detectFormat(path string) (psize, hdr int, origin int64, err error) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	head := make([]byte, 192*12+512)
	n, _ := io.ReadFull(f, head)
	head = head[:n]
	for _, ps := range []int{188, 192} {
		lim := ps * 2
		if lim > len(head) {
			lim = len(head)
		}
		for o := 0; o < lim; o++ {
			if o+ps*8 > len(head) {
				continue
			}
			ok := true
			for k := 0; k < 8; k++ {
				if head[o+k*ps] != SyncByte {
					ok = false
					break
				}
			}
			if !ok {
				continue
			}
			if ps == 188 {
				return 188, 0, int64(o), nil
			}
			if o >= 4 {
				return 192, 4, int64(o - 4), nil
			}
		}
	}
	err = i18n.Err("err.not_ts")
	return
}

// ---------------- PSI ----------------

type Section struct {
	buf    []byte
	active bool
}

func (s *Section) Feed(pusi bool, payload []byte) []byte {
	if pusi {
		if len(payload) == 0 {
			return nil
		}
		ptr := int(payload[0])
		if 1+ptr > len(payload) {
			return nil
		}
		s.buf = append([]byte(nil), payload[1+ptr:]...)
		s.active = true
	} else if s.active {
		s.buf = append(s.buf, payload...)
	} else {
		return nil
	}
	if len(s.buf) >= 3 {
		slen := int(s.buf[1]&0x0F)<<8 | int(s.buf[2])
		if len(s.buf) >= 3+slen {
			s.active = false
			return s.buf[:3+slen]
		}
	}
	return nil
}

// PayloadOf: o は TSパケット(188byte)の先頭
func PayloadOf(buf []byte, o int) []byte {
	afc := (buf[o+3] >> 4) & 3
	switch afc {
	case 1:
		return buf[o+4 : o+188]
	case 3:
		s := o + 5 + int(buf[o+4])
		if s < o+188 {
			return buf[s : o+188]
		}
	}
	return nil
}

func parsePAT(sec []byte) map[int]int {
	out := map[int]int{}
	if len(sec) < 12 || sec[0] != 0 {
		return out
	}
	slen := int(sec[1]&0x0F)<<8 | int(sec[2])
	end := 3 + slen - 4
	if end > len(sec) {
		end = len(sec)
	}
	for pos := 8; pos+4 <= end; pos += 4 {
		prog := int(sec[pos])<<8 | int(sec[pos+1])
		pid := int(sec[pos+2]&0x1F)<<8 | int(sec[pos+3])
		if prog != 0 {
			out[prog] = pid
		}
	}
	return out
}

type esInfo struct {
	stype byte
	pid   int
}

func parsePMT(sec []byte) (int, []esInfo) {
	if len(sec) < 16 || sec[0] != 2 {
		return -1, nil
	}
	pcrPID := int(sec[8]&0x1F)<<8 | int(sec[9])
	slen := int(sec[1]&0x0F)<<8 | int(sec[2])
	end := 3 + slen - 4
	if end > len(sec) {
		end = len(sec)
	}
	pilen := int(sec[10]&0x0F)<<8 | int(sec[11])
	pos := 12 + pilen
	var out []esInfo
	for pos+5 <= end {
		st := sec[pos]
		pid := int(sec[pos+1]&0x1F)<<8 | int(sec[pos+2])
		esl := int(sec[pos+3]&0x0F)<<8 | int(sec[pos+4])
		out = append(out, esInfo{st, pid})
		pos += 5 + esl
	}
	return pcrPID, out
}

// ---------------- PES / keyframe ----------------

func ParsePES(d []byte) (pts int64, has bool, es []byte) {
	if len(d) < 9 || d[0] != 0 || d[1] != 0 || d[2] != 1 {
		return 0, false, nil
	}
	flags := d[7]
	hl := int(d[8])
	if flags&0x80 != 0 && len(d) >= 14 {
		p := d[9:14]
		pts = int64(p[0]>>1&7)<<30 | int64(p[1])<<22 | int64(p[2]>>1)<<15 | int64(p[3])<<7 | int64(p[4]>>1)
		has = true
	}
	if 9+hl <= len(d) {
		es = d[9+hl:]
	}
	return
}

// ReadUE は、指数ゴロム符号（ue(v)）を、ビットの位置 bp から読む（値・次のビットの位置・読めたか）。
func ReadUE(data []byte, bp int) (int, int, bool) {
	zeros := 0
	for {
		b := bp >> 3
		if b >= len(data) {
			return 0, bp, false
		}
		bit := (data[b] >> (7 - uint(bp&7))) & 1
		bp++
		if bit == 1 {
			break
		}
		zeros++
		if zeros > 31 {
			return 0, bp, false
		}
	}
	val := 0
	for i := 0; i < zeros; i++ {
		b := bp >> 3
		if b >= len(data) {
			return 0, bp, false
		}
		val = val<<1 | int((data[b]>>(7-uint(bp&7)))&1)
		bp++
	}
	return (1 << uint(zeros)) - 1 + val, bp, true
}

var startCode = []byte{0, 0, 1}

func isKeyMPEG2(es []byte) bool {
	i := 0
	for {
		k := bytes.Index(es[i:], startCode)
		if k < 0 {
			return false
		}
		i += k
		if i+4 > len(es) {
			return false
		}
		if es[i+3] == 0 {
			return i+6 <= len(es) && (es[i+5]>>3)&7 == 1
		}
		i += 3
	}
}

func isKeyH264(es []byte) bool {
	i := 0
	hint := false
	for {
		k := bytes.Index(es[i:], startCode)
		if k < 0 {
			return false
		}
		i += k
		j := i + 3
		if j >= len(es) {
			return false
		}
		t := es[j] & 0x1F
		switch {
		case t == 5:
			return true
		case t == 7:
			hint = true
		case t == 6 && j+1 < len(es) && es[j+1] == 6:
			hint = true
		case t >= 1 && t <= 4:
			if !hint {
				return false
			}
			end := j + 12
			if end > len(es) {
				end = len(es)
			}
			rbsp := es[j+1 : end]
			_, bp, ok := ReadUE(rbsp, 0)
			if !ok {
				return false
			}
			st, _, ok := ReadUE(rbsp, bp)
			return ok && (st%5 == 2 || st%5 == 4)
		}
		i = j
	}
}

func isKeyHEVC(es []byte) bool {
	i := 0
	for {
		k := bytes.Index(es[i:], startCode)
		if k < 0 {
			return false
		}
		i += k
		j := i + 3
		if j+1 >= len(es) {
			return false
		}
		t := (es[j] >> 1) & 0x3F
		if t < 32 {
			return t >= 16 && t <= 21
		}
		i = j
	}
}

// 仕様: docs/spec/ts-input.md#キーフレームの検出
func isKey(vt byte, es []byte) bool {
	switch vt {
	case VTMPEG1, VTMPEG2:
		return isKeyMPEG2(es)
	case VTH264:
		return isKeyH264(es)
	case VTHEVC:
		return isKeyHEVC(es)
	}
	return false
}

// ---------------- scan ----------------

// 仕様: docs/spec/ts-input.md#映像ストリームの選び方
func Scan(path string, progress func(float64), cancel func() bool) (*TSInfo, error) {
	info := &TSInfo{Path: path}
	var err error
	info.PSize, info.Hdr, info.Origin, err = detectFormat(path)
	if err != nil {
		return nil, err
	}
	psize, hdr := info.PSize, info.Hdr
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	info.Total = (st.Size() - info.Origin) / int64(psize)
	if info.Total < 8 {
		return nil, i18n.Err("err.too_small")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	// ---- probe ----
	f.Seek(info.Origin, io.SeekStart)
	pb := make([]byte, psize*60000)
	n, _ := io.ReadFull(f, pb)
	pb = pb[:n]
	patAsm := &Section{}
	pmtAsm := map[int]*Section{}
	programs := map[int]int{}
	pmtStreams := map[int][]esInfo{}
	pmtPCR := map[int]int{}
	counts := map[int]int{}
	for i := 0; i+psize <= len(pb); i += psize {
		o := i + hdr
		if pb[o] != SyncByte {
			continue
		}
		pid := int(pb[o+1]&0x1F)<<8 | int(pb[o+2])
		counts[pid]++
		pusi := pb[o+1]&0x40 != 0
		if pid == 0 {
			if sec := patAsm.Feed(pusi, PayloadOf(pb, o)); sec != nil {
				programs = parsePAT(sec)
			}
		} else {
			isPMT := false
			for _, p := range programs {
				if p == pid {
					isPMT = true
					break
				}
			}
			if isPMT {
				a := pmtAsm[pid]
				if a == nil {
					a = &Section{}
					pmtAsm[pid] = a
				}
				if sec := a.Feed(pusi, PayloadOf(pb, o)); sec != nil {
					pmtPCR[pid], pmtStreams[pid] = parsePMT(sec)
				}
			}
		}
	}
	type cand struct {
		cnt, vpid, ppid int
		vt              byte
	}
	var cands []cand
	for ppid, ss := range pmtStreams {
		for _, e := range ss {
			if e.stype == VTMPEG1 || e.stype == VTMPEG2 || e.stype == VTH264 || e.stype == VTHEVC {
				cands = append(cands, cand{counts[e.pid], e.pid, ppid, e.stype})
			}
		}
	}
	if len(cands) == 0 {
		return nil, i18n.Err("err.no_video")
	}
	sort.Slice(cands, func(a, b int) bool {
		if cands[a].cnt != cands[b].cnt {
			return cands[a].cnt > cands[b].cnt
		}
		return cands[a].vpid < cands[b].vpid
	})
	vpid, vt, ppid := cands[0].vpid, cands[0].vt, cands[0].ppid
	pcrPID := pmtPCR[ppid]
	info.VideoPID, info.VideoType, info.PMTPID, info.PCRPID = vpid, vt, ppid, pcrPID
	info.psi = map[int][]psiEnt{0: nil, ppid: nil}

	// ---- main scan ----
	type rawKF struct {
		pkt  int64
		upts int64
	}
	var kfs []rawKF
	var firstPTS, lastUPTS int64
	haveFirst := false
	var lastU, off int64
	var pcrPrev int64
	haveLast := false
	curPkt := int64(-1)
	var curBuf []byte

	finalize := func() {
		if curPkt < 0 {
			return
		}
		pts, has, es := ParsePES(curBuf)
		if has {
			if haveLast && pts+off < lastU-(1<<32) {
				off += 1 << 33
			}
			u := pts + off
			lastU, haveLast = u, true
			if !haveFirst || u < firstPTS {
				firstPTS, haveFirst = u, true
			}
			if u > lastUPTS {
				lastUPTS = u
			}
			if isKey(vt, es) {
				kfs = append(kfs, rawKF{curPkt, u})
			}
		}
		curPkt = -1
	}

	f.Seek(info.Origin, io.SeekStart)
	buf := make([]byte, ChunkPackets*psize)
	var done int64
	for done < info.Total {
		if cancel != nil && cancel() {
			return nil, ErrCancel
		}
		want := int64(ChunkPackets)
		if info.Total-done < want {
			want = info.Total - done
		}
		n, _ := io.ReadFull(f, buf[:int(want)*psize])
		cnt := n / psize
		if cnt == 0 {
			break
		}
		for i := 0; i < cnt; i++ {
			o := i*psize + hdr
			if buf[o] != SyncByte {
				continue
			}
			b1 := buf[o+1]
			pid := int(b1&0x1F)<<8 | int(buf[o+2])
			if pid == pcrPID && buf[o+3]&0x20 != 0 && buf[o+4] >= 7 && buf[o+5]&0x10 != 0 {
				base := int64(buf[o+6])<<25 | int64(buf[o+7])<<17 | int64(buf[o+8])<<9 | int64(buf[o+9])<<1 | int64(buf[o+10])>>7
				ext := int64(buf[o+10]&1)<<8 | int64(buf[o+11])
				v := base*300 + ext
				const wrap = (int64(1) << 33) * 300
				if n := len(info.pcrVal); n == 0 {
					info.pcrPkt = append(info.pcrPkt, done+int64(i))
					info.pcrVal = append(info.pcrVal, v)
					pcrPrev = v
				} else {
					d := v - pcrPrev
					if d < 0 {
						d += wrap
					}
					if d > 27000000*10 { // 不連続: 進み0として扱う
						d = 0
					}
					pcrPrev = v
					info.pcrPkt = append(info.pcrPkt, done+int64(i))
					info.pcrVal = append(info.pcrVal, info.pcrVal[n-1]+d)
				}
			}
			if pid == vpid {
				if buf[o+3]&0xC0 != 0 {
					info.Scrambled = true
				}
				pl := PayloadOf(buf, o)
				if b1&0x40 != 0 {
					finalize()
					curPkt = done + int64(i)
					curBuf = append(curBuf[:0], pl...)
				} else if curPkt >= 0 && len(curBuf) < PESScanLimit {
					curBuf = append(curBuf, pl...)
				}
			} else if pid == 0 || pid == ppid {
				info.psi[pid] = append(info.psi[pid], psiEnt{done + int64(i), b1&0x40 != 0, buf[o+3] & 0x0F})
			}
		}
		done += int64(cnt)
		if progress != nil {
			progress(float64(done) / float64(info.Total))
		}
	}
	finalize()

	if len(kfs) == 0 {
		if info.Scrambled {
			return nil, i18n.Err("err.no_keyframe_scrambled")
		}
		return nil, i18n.Err("err.no_keyframe")
	}
	for _, k := range kfs {
		t := float64(k.upts-firstPTS) / 90000.0
		if t < 0 {
			t = 0
		}
		info.Keyframes = append(info.Keyframes, KF{k.pkt, t})
	}
	info.Duration = float64(lastUPTS-firstPTS)/90000.0 + 1.0/30.0
	info.FirstPTS = firstPTS % (1 << 33)
	return info, nil
}

// ---------------- export ----------------

// 仕様: docs/spec/cut-export.md#再生できるようにするための処理
func PSIPackets(info *TSInfo, src *os.File, start int64) ([][]byte, error) {
	var out [][]byte
	for _, pid := range []int{0, info.PMTPID} {
		ent := info.psi[pid]
		if len(ent) == 0 {
			continue
		}
		// start 未満の最後
		k := sort.Search(len(ent), func(i int) bool { return ent[i].idx >= start }) - 1
		for k >= 0 && !ent[k].pusi {
			k--
		}
		if k < 0 {
			continue
		}
		grp := []psiEnt{ent[k]}
		for j := k + 1; j < len(ent) && !ent[j].pusi && ent[j].idx < start; j++ {
			grp = append(grp, ent[j])
		}
		nxt := sort.Search(len(ent), func(i int) bool { return ent[i].idx >= start })
		raws := make([][]byte, 0, len(grp))
		for _, e := range grp {
			r := make([]byte, info.PSize)
			if _, err := src.ReadAt(r, info.Origin+e.idx*int64(info.PSize)); err != nil {
				return nil, err
			}
			raws = append(raws, r)
		}
		if nxt < len(ent) {
			ncc := int(ent[nxt].cc)
			n := len(raws)
			for i, r := range raws {
				r[info.Hdr+3] = r[info.Hdr+3]&0xF0 | byte((ncc-n+i)&0x0F)
			}
		}
		out = append(out, raws...)
	}
	return out, nil
}

// ATSTable: パケット番号 → 27MHz時刻 の補間器(M2TSのATS生成用)
// 仕様: docs/spec/cut-export.md#出力形式
type ATSTable struct {
	pkt []int64
	val []int64
	k   int
}

func NewATS(info *TSInfo) *ATSTable {
	t := &ATSTable{pkt: info.pcrPkt, val: info.pcrVal}
	if len(t.pkt) < 2 || t.pkt[len(t.pkt)-1] == t.pkt[0] {
		// PCRが無い: ビットレート一定と仮定
		dur := info.Duration
		if dur < 0.1 {
			dur = 0.1
		}
		bits := float64(info.Total) * float64(info.PSize) * 8
		end := int64(bits / (bits / dur) * 27000000)
		t.pkt = []int64{0, info.Total}
		t.val = []int64{0, end}
	}
	return t
}

func (t *ATSTable) At(p int64) int64 {
	n := len(t.pkt)
	if p <= t.pkt[0] {
		// 先頭より前: 最初の区間の傾きで外挿
		return t.val[0] - (t.pkt[0]-p)*t.slope(0)
	}
	if p >= t.pkt[n-1] {
		return t.val[n-1] + (p-t.pkt[n-1])*t.slope(n-2)
	}
	if t.k >= n-1 || t.pkt[t.k] > p {
		t.k = sort.Search(n, func(i int) bool { return t.pkt[i] > p }) - 1
	}
	for t.k < n-2 && t.pkt[t.k+1] <= p {
		t.k++
	}
	i := t.k
	dp := t.pkt[i+1] - t.pkt[i]
	if dp <= 0 {
		return t.val[i]
	}
	return t.val[i] + (p-t.pkt[i])*(t.val[i+1]-t.val[i])/dp
}

func (t *ATSTable) slope(i int) int64 { // 1パケットあたりの27MHz tick
	if i < 0 {
		i = 0
	}
	if i+1 >= len(t.pkt) {
		i = len(t.pkt) - 2
	}
	dp := t.pkt[i+1] - t.pkt[i]
	if dp <= 0 {
		return 0
	}
	return (t.val[i+1] - t.val[i]) / dp
}

// 仕様: docs/spec/cut-export.md
// Export: segments=[(startPkt,endPkt)] を連結して outPath へ。
// outPSize: 188(TS) / 192(M2TS・MTS・AVCHD) / 0=元と同じ。形式が違う場合はパケットを包み直すだけ(無劣化)。
func Export(info *TSInfo, segs [][2]int64, outPath string, outPSize int, progress func(float64), cancel func() bool) (int64, error) {
	var totalBytes int64
	for _, s := range segs {
		e := min(s[1], info.Total)
		if e > s[0] {
			totalBytes += (e - s[0]) * int64(info.PSize)
		}
	}
	if totalBytes == 0 {
		return 0, i18n.Err("err.nothing_to_export")
	}
	src, err := os.Open(info.Path)
	if err != nil {
		return 0, err
	}
	defer src.Close()
	var written int64
	err = WriteAtomic(outPath, func(dst io.Writer) error {
		w := NewPktWriter(info, dst, outPSize)
		for _, s := range segs {
			n, err := w.CopySeg(src, s[0], s[1], func(done int64) {
				if progress != nil {
					progress(float64(written+done) / float64(totalBytes))
				}
			}, cancel)
			written += n
			if err != nil {
				return err
			}
		}
		return w.Flush()
	})
	return written, err
}

// WriteAtomic は、outPath + ".part" に書いてから outPath に置き換える。失敗・中止のときは .part を消す。
// 仕様: docs/spec/cut-export.md
func WriteAtomic(outPath string, fn func(io.Writer) error) error {
	tmp := outPath + ".part"
	dst, err := os.Create(tmp)
	if err != nil {
		return err
	}
	if err := fn(dst); err != nil {
		dst.Close()
		os.Remove(tmp)
		return err
	}
	if err := dst.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, outPath); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// PktWriter は、元のパケットを出力形式（188 / 192 バイト）に包み直して書く。
// 仕様: docs/spec/cut-export.md#出力形式
type PktWriter struct {
	info  *TSInfo
	dst   io.Writer
	psize int
	ats   *ATSTable
	base  int64 // 区間の先頭の ATS（192 バイトで書くとき）
	buf   []byte
	// 書いたパケットの、PID ごとの最後の連続性カウンタ（区間をつなぐときに、次の区間を続きの値から始めるため）
	ccLast [8192]byte
	ccSeen [8192]bool
}

func NewPktWriter(info *TSInfo, dst io.Writer, outPSize int) *PktWriter {
	if outPSize == 0 {
		outPSize = info.PSize
	}
	w := &PktWriter{info: info, dst: dst, psize: outPSize}
	if outPSize == 192 && info.PSize == 188 {
		w.ats = NewATS(info)
	}
	return w
}

// StartSeg は、元のパケット番号 st から始まる区間を書き始める（192 バイトの ATS の起点を決める）。
func (w *PktWriter) StartSeg(st int64) {
	if w.ats != nil {
		w.base = w.ats.At(st)
	}
}

// put は、188 バイトの TS パケット p を書く。pkt は、到着時刻を決める元のパケット番号。raw は元の形式のままのパケット（あれば）。
func (w *PktWriter) Put(p []byte, pkt int64, raw []byte) {
	if pid := int(p[1]&0x1F)<<8 | int(p[2]); pid != 0x1FFF {
		w.ccLast[pid], w.ccSeen[pid] = p[3]&0x0F, true
	}
	switch {
	case w.psize == w.info.PSize && raw != nil:
		w.buf = append(w.buf, raw...)
	case w.psize == 188:
		w.buf = append(w.buf, p[:188]...)
	case w.ats != nil: // 188 → 192: TP_extra_header（30 ビットの ATS）を付ける
		v := uint32((w.ats.At(pkt) - w.base) & 0x3FFFFFFF)
		w.buf = append(w.buf, byte(v>>24), byte(v>>16), byte(v>>8), byte(v))
		w.buf = append(w.buf, p[:188]...)
	default: // 192 → 192 で、作ったパケット: 元の同じ位置の TP_extra_header を使う
		w.buf = append(w.buf, raw[:w.info.Hdr]...)
		w.buf = append(w.buf, p[:188]...)
	}
}

// NextCC は、PID の次のペイロードのあるパケットに付ける連続性カウンタ（まだ書いていなければ ok は false）。
// スマートカットで作り直した区間を、前の区間に途切れずにつなぐのに使う。
func (w *PktWriter) NextCC(pid int) (cc byte, ok bool) {
	if !w.ccSeen[pid] {
		return 0, false
	}
	return (w.ccLast[pid] + 1) & 0x0F, true
}

func (w *PktWriter) FlushIfLarge() error {
	if len(w.buf) < 4<<20 {
		return nil
	}
	return w.Flush()
}

func (w *PktWriter) Flush() error {
	if len(w.buf) == 0 {
		return nil
	}
	_, err := w.dst.Write(w.buf)
	w.buf = w.buf[:0]
	return err
}

// CopySeg は、元のパケット [st, e) を無劣化で書く。done には、読んだバイト数を渡す。
func (w *PktWriter) CopySeg(src *os.File, st, e int64, done func(int64), cancel func() bool) (int64, error) {
	info := w.info
	e = min(e, info.Total)
	if e <= st {
		return 0, nil
	}
	w.StartSeg(st)
	raws, err := PSIPackets(info, src, st)
	if err != nil {
		return 0, err
	}
	for _, r := range raws {
		w.Put(r[info.Hdr:], st, r)
	}
	// 区間より前から始まっている PES（音声・字幕など）の残りのかけらは書き出さない。
	// 各 PID は、区間に入って最初の payload_unit_start から書き出す。
	// 仕様: docs/spec/bugs/001_partial-audio-at-cut-start.md#修正方針
	var started [8192]bool
	keep := func(p []byte) bool { // p は 188 バイトの TS パケット
		pid := int(p[1]&0x1F)<<8 | int(p[2])
		switch {
		case started[pid]:
			return true
		case pid == 0 || pid == info.PMTPID || pid == 0x1FFF:
			return true // PAT/PMT は先頭に入れ直したものと連続性カウンタをつなげてある。ヌルパケットはそのまま
		case p[1]&0x40 != 0:
			started[pid] = true
			return true
		}
		return p[3]&0x10 == 0 // ペイロードの無いパケット（PCR だけ等）は残す
	}
	buf := make([]byte, 8<<20)
	pos := info.Origin + st*int64(info.PSize)
	cur := st
	remain := (e - st) * int64(info.PSize)
	var written int64
	for remain > 0 {
		if cancel != nil && cancel() {
			return written, ErrCancel
		}
		n := min(int64(len(buf)), remain)
		rn, rerr := src.ReadAt(buf[:n], pos)
		if rn > 0 {
			np := rn / info.PSize
			for k := 0; k < np; k++ {
				raw := buf[k*info.PSize : (k+1)*info.PSize]
				if keep(raw[info.Hdr:]) {
					w.Put(raw[info.Hdr:], cur+int64(k), raw)
				}
			}
			if err := w.Flush(); err != nil {
				return written, err
			}
			rn = np * info.PSize
			cur += int64(np)
			pos += int64(rn)
			remain -= int64(rn)
			written += int64(rn)
			if done != nil {
				done(written)
			}
		}
		if rerr != nil && rn == 0 {
			if rerr == io.EOF {
				break
			}
			return written, rerr
		}
	}
	return written, nil
}

// 仕様: docs/spec/cut-export.md#カット位置
// SnapRange: 秒指定 → 指定範囲を含む外側のキーフレーム境界
func SnapRange(info *TSInfo, t0, t1 float64) (int64, int64) {
	b := info.Boundaries()
	i := sort.Search(len(b), func(k int) bool { return b[k].T > t0 }) - 1
	if i < 0 {
		i = 0
	}
	j := sort.Search(len(b), func(k int) bool { return b[k].T >= t1 })
	if j > len(b)-1 {
		j = len(b) - 1
	}
	return b[i].Pkt, b[j].Pkt
}

func FmtTime(t float64) string {
	if t < 0 {
		t = 0
	}
	ms := int64(t*1000 + 0.5)
	h := ms / 3600000
	ms %= 3600000
	m := ms / 60000
	ms %= 60000
	return fmt.Sprintf("%d:%02d:%02d.%03d", h, m, ms/1000, ms%1000)
}

func FmtSize(n int64) string {
	f := float64(n)
	units := []string{"B", "KB", "MB", "GB", "TB"}
	u := 0
	for f >= 1024 && u < len(units)-1 {
		f /= 1024
		u++
	}
	if u == 0 {
		return fmt.Sprintf("%d B", n)
	}
	return fmt.Sprintf("%.1f %s", f, units[u])
}
