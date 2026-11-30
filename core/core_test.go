package core

// 受入基準の自動テスト。
// 仕様: docs/spec/ts-input.md#受入基準
// 仕様: docs/spec/cut-export.md#受入基準
//
// テスト用の TS は実行のたびに ffmpeg で合成する（録画ファイルは著作権の都合でリポジトリに入れない）。
// ffmpeg / ffprobe が無い環境では該当テストを skip する。CI では KITTOKU_REQUIRE_FFMPEG=1 で skip を失敗扱いにする。

import (
	"bytes"
	"github.com/yuki-untitled/kittoku/internal/testts"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// ---------------------------------------------------------------- helpers

func mustScan(t *testing.T, path string) *TSInfo {
	t.Helper()
	info, err := Scan(path, nil, nil)
	if err != nil {
		t.Fatalf("Scan(%s): %v", filepath.Base(path), err)
	}
	return info
}

// packets: 出力ファイルを 188 バイトの TS パケット列として返す（192 なら先頭4バイトを除く）
func packets(t *testing.T, data []byte, psize int) [][]byte {
	t.Helper()
	if len(data)%psize != 0 {
		t.Fatalf("ファイル長 %d がパケット長 %d の倍数ではない", len(data), psize)
	}
	hdr := psize - 188
	var out [][]byte
	for o := 0; o < len(data); o += psize {
		pk := data[o+hdr : o+psize]
		if pk[0] != SyncByte {
			t.Fatalf("パケット %d に同期バイトが無い", o/psize)
		}
		out = append(out, pk)
	}
	return out
}

func pidOf(pk []byte) int { return int(pk[1]&0x1F)<<8 | int(pk[2]) }

// firstPMT: パケット列の先頭から最初に完成する PMT の ES 一覧
func firstPMT(t *testing.T, pks [][]byte) []esInfo {
	t.Helper()
	pat := &Section{}
	pmtPID := -1
	pmt := &Section{}
	for _, pk := range pks {
		pid := pidOf(pk)
		pusi := pk[1]&0x40 != 0
		if pid == 0 && pmtPID < 0 {
			if s := pat.Feed(pusi, PayloadOf(pk, 0)); s != nil {
				for _, v := range parsePAT(s) {
					pmtPID = v
				}
			}
		} else if pid == pmtPID {
			if s := pmt.Feed(pusi, PayloadOf(pk, 0)); s != nil {
				_, es := parsePMT(s)
				return es
			}
		}
	}
	t.Fatal("PMT が見つからない")
	return nil
}

func ffprobe(t *testing.T, args ...string) string {
	t.Helper()
	b, err := exec.Command("ffprobe", append([]string{"-v", "error"}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("ffprobe %v: %v\n%s", args, err, b)
	}
	return strings.TrimSpace(string(b))
}

func export1(t *testing.T, info *TSInfo, a, b int, outPSize int, name string) (string, []byte) {
	t.Helper()
	out := filepath.Join(t.TempDir(), name)
	seg := [][2]int64{{info.Keyframes[a].Pkt, info.Keyframes[b].Pkt}}
	if _, err := Export(info, seg, out, outPSize, nil, nil); err != nil {
		t.Fatalf("Export: %v", err)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	return out, data
}

func srcBytes(t *testing.T, info *TSInfo, from, to int64) []byte {
	t.Helper()
	all, err := os.ReadFile(info.Path)
	if err != nil {
		t.Fatal(err)
	}
	ps := int64(info.PSize)
	return all[info.Origin+from*ps : info.Origin+to*ps]
}

// ---------------------------------------------------------------- ts-input.md

// 仕様: docs/spec/ts-input.md#受入基準 1
func TestScan_MPEG2_188(t *testing.T) {
	info := mustScan(t, testts.Fixtures(t).MPEG2)
	if info.PSize != 188 {
		t.Errorf("PSize = %d, want 188", info.PSize)
	}
	if info.CodecName() != "MPEG-2" {
		t.Errorf("codec = %s, want MPEG-2", info.CodecName())
	}
	// 約6秒・GOP 15（約0.5秒）→ キーフレームは 12 前後
	if n := len(info.Keyframes); n < 10 || n > 14 {
		t.Errorf("keyframes = %d, want 10..14", n)
	}
	if info.Duration < 5.5 || info.Duration > 6.5 {
		t.Errorf("duration = %.3f, want 約6秒", info.Duration)
	}
}

// 仕様: docs/spec/ts-input.md#受入基準 2
func TestScan_H264_M2TS(t *testing.T) {
	info := mustScan(t, testts.Fixtures(t).H264M2TS)
	if info.PSize != 192 {
		t.Errorf("PSize = %d, want 192", info.PSize)
	}
	if info.CodecName() != "H.264" {
		t.Errorf("codec = %s, want H.264", info.CodecName())
	}
	if len(info.Keyframes) < 5 {
		t.Errorf("keyframes = %d, want >= 5", len(info.Keyframes))
	}
}

// 仕様: docs/spec/ts-input.md#キーフレームの検出（HEVC）
func TestScan_HEVC(t *testing.T) {
	info := mustScan(t, testts.Fixtures(t).HEVC)
	if info.CodecName() != "HEVC" {
		t.Errorf("codec = %s, want HEVC", info.CodecName())
	}
	if len(info.Keyframes) < 5 {
		t.Errorf("keyframes = %d, want >= 5", len(info.Keyframes))
	}
}

// 仕様: docs/spec/ts-input.md#受入基準 3
func TestScan_IgnoresExtension(t *testing.T) {
	src, _ := os.ReadFile(testts.Fixtures(t).MPEG2)
	p := filepath.Join(t.TempDir(), "renamed.m2ts")
	os.WriteFile(p, src, 0o644)
	if info := mustScan(t, p); info.PSize != 188 {
		t.Errorf("PSize = %d, want 188", info.PSize)
	}
}

// 仕様: docs/spec/ts-input.md#受入基準 4
func TestScan_LeadingGarbage(t *testing.T) {
	f := testts.Fixtures(t)
	want := mustScan(t, f.MPEG2)
	src, _ := os.ReadFile(f.MPEG2)
	p := filepath.Join(t.TempDir(), "garbage.ts")
	os.WriteFile(p, append(bytes.Repeat([]byte{0x00}, 100), src...), 0o644)
	got := mustScan(t, p)
	if len(got.Keyframes) != len(want.Keyframes) {
		t.Fatalf("keyframes = %d, want %d", len(got.Keyframes), len(want.Keyframes))
	}
	for i := range got.Keyframes {
		if got.Keyframes[i].T != want.Keyframes[i].T {
			t.Errorf("KF[%d].T = %.4f, want %.4f", i, got.Keyframes[i].T, want.Keyframes[i].T)
		}
	}
}

func scanErr(t *testing.T, path, wantSub string) {
	t.Helper()
	_, err := Scan(path, nil, nil)
	if err == nil {
		t.Fatalf("Scan(%s) はエラーになるべき", filepath.Base(path))
	}
	if !strings.Contains(err.Error(), wantSub) {
		t.Errorf("error = %q, want に %q を含む", err, wantSub)
	}
}

// 仕様: docs/spec/ts-input.md#受入基準 5
func TestScan_NotTS(t *testing.T) {
	scanErr(t, testts.Fixtures(t).MP4, "MPEG-TSとして認識できません")
}

// 仕様: docs/spec/ts-input.md#受入基準 6
func TestScan_NoVideo(t *testing.T) {
	scanErr(t, testts.Fixtures(t).AudioOnly, "映像ストリームが見つかりません")
}

// 仕様: docs/spec/ts-input.md#受入基準 7
func TestScan_Scrambled(t *testing.T) {
	f := testts.Fixtures(t)
	vpid := mustScan(t, f.MPEG2).VideoPID
	data, _ := os.ReadFile(f.MPEG2)
	for o := 0; o+188 <= len(data); o += 188 {
		pk := data[o : o+188]
		if pidOf(pk) != vpid {
			continue
		}
		pk[3] |= 0x80 // transport_scrambling_control = 10
		if pl := PayloadOf(pk, 0); pl != nil {
			for i := range pl {
				pl[i] = 0xFF // 暗号化されて読めない状態を模す
			}
		}
	}
	p := filepath.Join(t.TempDir(), "scrambled.ts")
	os.WriteFile(p, data, 0o644)
	scanErr(t, p, "スクランブル")
}

// 仕様: docs/spec/ts-input.md#受入基準 8
func TestScan_PTSWrap(t *testing.T) {
	info := mustScan(t, testts.Fixtures(t).Wrap)
	for i := 1; i < len(info.Keyframes); i++ {
		if info.Keyframes[i].T < info.Keyframes[i-1].T {
			t.Fatalf("KF[%d].T=%.3f が KF[%d].T=%.3f より小さい（時刻が巻き戻った）",
				i, info.Keyframes[i].T, i-1, info.Keyframes[i-1].T)
		}
	}
	if info.Duration < 7 || info.Duration > 9 {
		t.Errorf("duration = %.3f, want 約8秒", info.Duration)
	}
}

// 仕様: docs/spec/ts-input.md#受入基準 9
func TestScan_Cancel(t *testing.T) {
	_, err := Scan(testts.Fixtures(t).MPEG2, nil, func() bool { return true })
	if err != ErrCancel {
		t.Errorf("err = %v, want ErrCancel", err)
	}
}

// ---------------------------------------------------------------- cut-export.md

// 仕様: docs/spec/cut-export.md#受入基準 1
// 出力は「先頭に入れ直した PAT/PMT」＋「元の範囲のパケット（区間より前から続く PES のかけらを除く）」で、
// 残したパケットは順番も中身も元と 1 バイトも違わない。
func TestExport_Lossless(t *testing.T) {
	info := mustScan(t, testts.Fixtures(t).MPEG2)
	_, out := export1(t, info, 3, 7, 0, "out.ts")
	src := packets(t, srcBytes(t, info, info.Keyframes[3].Pkt, info.Keyframes[7].Pkt), 188)
	got := packets(t, out, 188)

	// 先頭に足されたのは PAT/PMT だけで、両方とも入っている
	n := 0
	seen := map[int]bool{}
	for n < len(got) && (pidOf(got[n]) == 0 || pidOf(got[n]) == info.PMTPID) {
		seen[pidOf(got[n])] = true
		n++
	}
	if !seen[0] || !seen[info.PMTPID] {
		t.Errorf("先頭に PAT と PMT の両方が入っていない (PAT=%v PMT=%v)", seen[0], seen[info.PMTPID])
	}
	rest := got[n:]

	// 元の範囲から、除いてよいかけらだけを除くと、残りと完全に一致する
	started := map[int]bool{}
	j, dropped := 0, 0
	for i, pk := range src {
		pid := pidOf(pk)
		if pk[1]&0x40 != 0 {
			started[pid] = true
		}
		if j < len(rest) && bytes.Equal(rest[j], pk) {
			j++
			continue
		}
		partial := pid != 0 && pid != info.PMTPID && pid != 0x1FFF && !started[pid] && pk[3]&0x10 != 0
		if !partial {
			t.Fatalf("元の範囲のパケット %d (PID 0x%X) が出力に無い（除いてよいかけらではない）", i, pid)
		}
		dropped++
	}
	if j != len(rest) {
		t.Fatalf("出力に元の範囲に無いパケットがある（%d / %d パケットしか一致しない）", j, len(rest))
	}
	t.Logf("除いたかけら: %d パケット", dropped)
}

// 仕様: docs/spec/bugs/001_partial-audio-at-cut-start.md#受入基準 3
// 音声のかたまり（PES）の途中から切り始めても、出力の各 PID は PES / セクションの先頭から始まる。
// ffmpeg で合成した TS は音声の PES をまとめて並べるため、キーフレームが PES の途中に来ない。
// そこで、音声 PES の途中のパケットを区間の開始にして確かめる（実際の放送ではキーフレームの位置でも起きる）。
func TestExport_NoPartialPESAtStart(t *testing.T) {
	info := mustScan(t, testts.Fixtures(t).MPEG2)
	all := packets(t, srcBytes(t, info, 0, info.Total), 188)
	es := firstPMT(t, all)
	audio := -1
	for _, e := range es {
		if e.pid != info.VideoPID {
			audio = e.pid
			break
		}
	}
	start := int64(-1)
	for i := int(info.Keyframes[2].Pkt); i < len(all); i++ {
		pk := all[i]
		if pidOf(pk) == audio && pk[1]&0x40 == 0 && pk[3]&0x10 != 0 {
			start = int64(i)
			break
		}
	}
	if audio < 0 || start < 0 {
		t.Fatal("音声 PES の途中のパケットが見つからない")
	}
	out := filepath.Join(t.TempDir(), "midpes.ts")
	if _, err := Export(info, [][2]int64{{start, info.Keyframes[8].Pkt}}, out, 0, nil, nil); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(out)
	first := map[int]bool{}
	for _, pk := range packets(t, data, 188) {
		pid := pidOf(pk)
		if pid == 0x1FFF || pk[3]&0x10 == 0 || first[pid] {
			continue
		}
		first[pid] = true
		if pk[1]&0x40 == 0 {
			t.Errorf("PID 0x%X の最初のパケットが、かたまりの途中から始まっている", pid)
		}
	}
	if !first[audio] {
		t.Error("音声が出力に無い")
	}
	// 区間の開始がキーフレームではないため映像側の警告は出る。音声デコーダ（mp2）のメッセージだけを見る
	b, err := exec.Command("ffmpeg", "-v", "error", "-i", out, "-map", "0:a", "-f", "null", "-").CombinedOutput()
	if err != nil {
		t.Fatalf("ffmpeg: %v\n%s", err, b)
	}
	for _, l := range strings.Split(string(b), "\n") {
		if strings.Contains(l, "[mp2") {
			t.Errorf("音声のデコードでエラー: %s", l)
		}
	}
}

// 仕様: docs/spec/cut-export.md#受入基準 2
func TestExport_PlayableFromMidKeyframe(t *testing.T) {
	f := testts.Fixtures(t)
	info := mustScan(t, f.MPEG2)
	out, _ := export1(t, info, 4, 8, 0, "mid.ts")
	want := ffprobe(t, "-show_entries", "stream=codec_type", "-of", "csv=p=0", f.MPEG2)
	got := ffprobe(t, "-show_entries", "stream=codec_type", "-of", "csv=p=0", out)
	if got != want {
		t.Errorf("ストリーム構成 = %q, want %q", got, want)
	}
	b, err := exec.Command("ffmpeg", "-v", "error", "-i", out, "-map", "0:v", "-frames:v", "1", "-f", "null", "-").CombinedOutput()
	if err != nil || len(bytes.TrimSpace(b)) != 0 {
		t.Errorf("先頭フレームのデコードでエラー: %v\n%s", err, b)
	}
}

// 仕様: docs/spec/cut-export.md#受入基準 3（字幕・データ放送・副音声を含む全 PID が残る）
func TestExport_KeepsAllPIDs(t *testing.T) {
	info := mustScan(t, testts.Fixtures(t).MPEG2)
	_, out := export1(t, info, 2, 9, 0, "pids.ts")
	set := func(pks [][]byte) map[int]bool {
		m := map[int]bool{}
		for _, pk := range pks {
			m[pidOf(pk)] = true
		}
		return m
	}
	want := set(packets(t, srcBytes(t, info, info.Keyframes[2].Pkt, info.Keyframes[9].Pkt), 188))
	got := set(packets(t, out, 188))
	for pid := range want {
		if !got[pid] {
			t.Errorf("PID 0x%X が出力に無い", pid)
		}
	}
	if len(firstPMT(t, packets(t, out, 188))) != 3 {
		t.Error("PMT に 映像+音声2本 の 3 ストリームが載っていない")
	}
}

// 仕様: docs/spec/cut-export.md#受入基準 4
func TestExport_PMTSwitch(t *testing.T) {
	f := testts.Fixtures(t)
	info := mustScan(t, f.PMTSwitch)
	split := f.PMTSplit / 188
	var before, after = -1, -1
	for i, k := range info.Keyframes {
		if k.Pkt < split-200 && i+1 < len(info.Keyframes) && info.Keyframes[i+1].Pkt < split {
			before = i
		}
		if after < 0 && k.Pkt > split+200 {
			after = i
		}
	}
	if before < 0 || after < 0 || after+2 >= len(info.Keyframes) {
		t.Fatalf("切り替え前後のキーフレームが見つからない (before=%d after=%d)", before, after)
	}
	_, outA := export1(t, info, before, before+1, 0, "a.ts")
	_, outB := export1(t, info, after, after+2, 0, "b.ts")
	if n := len(firstPMT(t, packets(t, outA, 188))); n != 2 {
		t.Errorf("切り替え前から切った出力の PMT: %d ストリーム, want 2", n)
	}
	if n := len(firstPMT(t, packets(t, outB, 188))); n != 3 {
		t.Errorf("切り替え後から切った出力の PMT: %d ストリーム, want 3", n)
	}
}

// 仕様: docs/spec/cut-export.md#受入基準 5
func TestExport_ContinuityCounter(t *testing.T) {
	info := mustScan(t, testts.Fixtures(t).MPEG2)
	_, out := export1(t, info, 3, 8, 0, "cc.ts")
	last := map[int]int{}
	for i, pk := range packets(t, out, 188) {
		pid := pidOf(pk)
		if pid == 0x1FFF {
			continue
		}
		cc := int(pk[3] & 0x0F)
		hasPayload := pk[3]&0x10 != 0
		if prev, ok := last[pid]; ok {
			want := prev
			if hasPayload {
				want = (prev + 1) & 0x0F
			}
			if cc != want {
				t.Fatalf("パケット %d (PID 0x%X): CC=%d, want %d", i, pid, cc, want)
			}
		}
		last[pid] = cc
	}
}

// 仕様: docs/spec/cut-export.md#受入基準 5
// 元の録画で PAT/PMT の連続性カウンタが飛んでいても（受信不良でパケットが欠けた録画など）、
// 先頭に入れ直した PAT/PMT から、続く元の PAT/PMT へカウンタがつながる。
func TestExport_ContinuityCounter_SourceGaps(t *testing.T) {
	f := testts.Fixtures(t)
	pmtPID := mustScan(t, f.MPEG2).PMTPID
	data, _ := os.ReadFile(f.MPEG2)
	n := 0
	for o := 0; o+188 <= len(data); o += 188 {
		if pid := pidOf(data[o:]); pid == 0 || pid == pmtPID {
			data[o+3] = data[o+3]&0xF0 | byte((n*5)&0x0F) // カウンタを 5 ずつ飛ばし、パケットの欠落を模す
			n++
		}
	}
	p := filepath.Join(t.TempDir(), "ccgap.ts")
	os.WriteFile(p, data, 0o644)
	info := mustScan(t, p)
	_, out := export1(t, info, 3, 8, 0, "ccgap_out.ts")
	pks := packets(t, out, 188)
	for _, pid := range []int{0, pmtPID} {
		var ccs []int
		for _, pk := range pks {
			if pidOf(pk) == pid {
				ccs = append(ccs, int(pk[3]&0x0F))
			}
		}
		if len(ccs) < 2 {
			t.Fatalf("PID 0x%X のパケットが足りない", pid)
		}
		if ccs[1] != (ccs[0]+1)&0x0F {
			t.Errorf("PID 0x%X: 入れ直したパケットの CC=%d の次が %d（%d であるべき）", pid, ccs[0], ccs[1], (ccs[0]+1)&0x0F)
		}
	}
}

// 仕様: docs/spec/cut-export.md#受入基準 6
func TestExport_TSToM2TS(t *testing.T) {
	info := mustScan(t, testts.Fixtures(t).MPEG2)
	_, out := export1(t, info, 2, 6, 192, "out.m2ts")
	packets(t, out, 192) // 192 バイトで同期が取れること
	var prev uint32
	for o := 0; o < len(out); o += 192 {
		ats := uint32(out[o])<<24 | uint32(out[o+1])<<16 | uint32(out[o+2])<<8 | uint32(out[o+3])
		ats &= 0x3FFFFFFF
		if o == 0 && ats != 0 {
			t.Fatalf("先頭の ATS = %d, want 0", ats)
		}
		if ats < prev {
			t.Fatalf("パケット %d で ATS が減った (%d < %d)", o/192, ats, prev)
		}
		prev = ats
	}
	if prev == 0 {
		t.Error("ATS が増えていない")
	}
}

// 仕様: docs/spec/cut-export.md#受入基準 7
func TestExport_M2TSToTS(t *testing.T) {
	info := mustScan(t, testts.Fixtures(t).H264M2TS)
	if len(info.Keyframes) < 4 {
		t.Fatalf("keyframes = %d", len(info.Keyframes))
	}
	same, _ := export1(t, info, 1, 3, 0, "same.m2ts")
	conv, data := export1(t, info, 1, 3, 188, "conv.ts")
	packets(t, data, 188)
	frames := func(p string) string {
		return ffprobe(t, "-count_frames", "-select_streams", "v", "-show_entries", "stream=nb_read_frames", "-of", "csv=p=0", p)
	}
	want, got := frames(same), frames(conv)
	if got != want {
		t.Errorf("映像フレーム数 = %s, want %s（元の形式のまま書き出した場合）", got, want)
	}
	// 区間は KF[1]..KF[3] の約2秒 = 29.97fps で約60フレーム
	if n, _ := strconv.Atoi(got); n < 58 || n > 62 {
		t.Errorf("映像フレーム数 = %d, want 約60", n)
	}
}

// 仕様: docs/spec/cut-export.md#受入基準 9
func TestExport_Join(t *testing.T) {
	info := mustScan(t, testts.Fixtures(t).MPEG2)
	k := info.Keyframes
	segs := [][2]int64{{k[1].Pkt, k[3].Pkt}, {k[5].Pkt, k[6].Pkt}, {k[8].Pkt, k[10].Pkt}}
	out := filepath.Join(t.TempDir(), "join.ts")
	if _, err := Export(info, segs, out, 0, nil, nil); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(out)
	pks := packets(t, data, 188)
	var body int64
	for _, s := range segs {
		body += s[1] - s[0]
	}
	// 各区間の先頭に PAT が入れ直されている: 出力の PAT は、元の各区間に含まれる PAT の合計より 3 つ以上多い
	countPAT := func(pks [][]byte) int {
		n := 0
		for _, pk := range pks {
			if pidOf(pk) == 0 {
				n++
			}
		}
		return n
	}
	srcPAT := 0
	for _, sg := range segs {
		srcPAT += countPAT(packets(t, srcBytes(t, info, sg[0], sg[1]), 188))
	}
	if got := countPAT(pks); got < srcPAT+3 {
		t.Errorf("出力の PAT が %d 個（元の区間の合計 %d 個 + 各区間の先頭 3 個 以上のはず）", got, srcPAT)
	}
	if int64(len(pks)) > body+8*3 {
		t.Errorf("区間の合計 %d パケットに対し、出力が %d パケットと多すぎる", body, len(pks))
	}
	ffprobe(t, "-show_entries", "format=duration", "-of", "csv=p=0", out) // 読めること
}

// 仕様: docs/spec/cut-export.md#受入基準 10
func TestExport_CancelLeavesNothing(t *testing.T) {
	info := mustScan(t, testts.Fixtures(t).MPEG2)
	dir := t.TempDir()
	out := filepath.Join(dir, "cancel.ts")
	seg := [][2]int64{{info.Keyframes[0].Pkt, info.Total}}
	_, err := Export(info, seg, out, 0, nil, func() bool { return true })
	if err != ErrCancel {
		t.Fatalf("err = %v, want ErrCancel", err)
	}
	ents, _ := os.ReadDir(dir)
	if len(ents) != 0 {
		t.Errorf("中止後にファイルが残っている: %v", ents[0].Name())
	}
}

// 仕様: docs/spec/cut-export.md#カット位置（時刻指定は外側のキーフレームに広げる）
func TestSnapRange(t *testing.T) {
	info := mustScan(t, testts.Fixtures(t).MPEG2)
	k := info.Keyframes
	t0 := (k[2].T + k[3].T) / 2
	t1 := (k[6].T + k[7].T) / 2
	s, e := SnapRange(info, t0, t1)
	if s != k[2].Pkt {
		t.Errorf("開始 = パケット %d, want KF[2]=%d", s, k[2].Pkt)
	}
	if e != k[7].Pkt {
		t.Errorf("終了 = パケット %d, want KF[7]=%d", e, k[7].Pkt)
	}
	// ちょうどキーフレームの時刻なら、そのキーフレーム
	s, e = SnapRange(info, k[4].T, k[5].T)
	if s != k[4].Pkt || e != k[5].Pkt {
		t.Errorf("境界ちょうど: (%d,%d), want (%d,%d)", s, e, k[4].Pkt, k[5].Pkt)
	}
	// 末尾を越えたらファイル末尾
	if _, e = SnapRange(info, 0, info.Duration+100); e != info.Total {
		t.Errorf("末尾越え: 終了 = %d, want Total=%d", e, info.Total)
	}
}
