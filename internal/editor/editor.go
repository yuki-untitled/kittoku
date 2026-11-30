// Package editor は、画面に依存しない編集の状態（現在位置・選択範囲・区間リスト・モード・スマートカット）を扱う。
// Mac 版の画面は、これを橋渡し（mac/bridge）を通して使う。
// 仕様: docs/spec/gui.md
package editor

import (
	"errors"
	"fmt"
	"github.com/yuki-untitled/kittoku/core/captions"
	"github.com/yuki-untitled/kittoku/core/project"
	"github.com/yuki-untitled/kittoku/core/smartcut"
	"path/filepath"
	"sort"
	"strings"

	"github.com/yuki-untitled/kittoku/core"
	"github.com/yuki-untitled/kittoku/i18n"
)

// Session は、開いている 1 本の録画の編集の状態。
// 位置は、スマートカットがオフならキーフレームの境界（Bounds）の番号、オンならフレームの番号（末尾は Frames.Len()）。
type Session struct {
	Info   *core.TSInfo
	Bounds []core.KF
	Frames *smartcut.Frames // スマートカットのフレームの一覧（読むまでは nil）

	Cur, In, Out int
	Segs         [][2]int
	// Remove: true なら Segs は「消す区間」。仕様: docs/spec/remove-mode.md#モード
	Remove bool
	// Smart: スマートカット。仕様: docs/spec/smart-cut.md
	Smart bool
	// Captions: 字幕（読み終わるまでは nil。CaptionsLoaded で区別する）。仕様: docs/spec/captions.md
	Captions       []captions.Caption
	CaptionsLoaded bool
	// Side: サムネイル一覧の、現在位置の片側に並べる枚数（画面の幅から決める）。仕様: docs/spec/preview.md#サムネイル一覧
	Side int
}

// New は、解析済みの録画から、先頭にいて全体を選んだ状態を作る。
func New(info *core.TSInfo) *Session {
	b := info.Boundaries()
	return &Session{Info: info, Bounds: b, Out: len(b) - 1, Side: 3}
}

// SmartOn は、スマートカットがオンで、フレームの一覧も読んであるか（位置がフレームの番号になっているか）。
func (s *Session) SmartOn() bool { return s.Smart && s.Frames != nil }

// End は、末尾の位置の番号。
func (s *Session) End() int { return s.PosCount() - 1 }

// PosCount は、位置の数。
func (s *Session) PosCount() int {
	if s.SmartOn() {
		return s.Frames.Len() + 1
	}
	return len(s.Bounds)
}

// PosT は、位置 i の時刻（秒）。
func (s *Session) PosT(i int) float64 {
	if s.SmartOn() {
		return s.Frames.Time(i)
	}
	return s.Bounds[i].T
}

// PosPkt は、位置 i のおおよそのパケット番号（大きさの見積もりに使う）。
func (s *Session) PosPkt(i int) int64 {
	if s.SmartOn() {
		if i >= s.Frames.Len() {
			return s.Info.Total
		}
		k := s.Frames.KeyAtOrBefore(i)
		per := s.Info.Total / int64(max(1, s.Frames.Len()))
		return s.Frames.Disp[k].Pkt + int64(i-k)*per
	}
	return s.Bounds[i].Pkt
}

// NearestPos は、時刻 t に最も近い位置。
func (s *Session) NearestPos(t float64) int {
	if s.SmartOn() {
		return s.Frames.Nearest(t)
	}
	k := sort.Search(len(s.Bounds), func(i int) bool { return s.Bounds[i].T >= t })
	if k > 0 && (k == len(s.Bounds) || t-s.Bounds[k-1].T < s.Bounds[k].T-t) {
		k--
	}
	return k
}

// GoTo は、現在位置を i に移す（端で止まる）。
// 仕様: docs/spec/gui.md#位置の移動すべてキーフレーム単位
func (s *Session) GoTo(i int) { s.Cur = min(max(i, 0), s.End()) }

// JumpKey は、スマートカットのとき、前（dir < 0）/ 次（dir > 0）のキーフレームへ移る。オフなら 1 つ動く。
// 仕様: docs/spec/smart-cut.md#有効化と位置の指定
func (s *Session) JumpKey(dir int) {
	if !s.SmartOn() {
		s.GoTo(s.Cur + dir)
		return
	}
	if dir < 0 {
		s.GoTo(s.Frames.KeyAtOrBefore(s.Cur - 1))
	} else {
		s.GoTo(s.Frames.KeyAtOrAfter(s.Cur + 1))
	}
}

// SetIn は、現在位置を開始にする。終了が開始より前なら、終了を末尾に戻す。
// 仕様: docs/spec/gui.md#範囲と区間
func (s *Session) SetIn() {
	s.In = s.Cur
	if s.Out <= s.In {
		s.Out = s.End()
	}
}

// SetOut は、現在位置を終了にする。開始が終了より後なら、開始を先頭に戻す。
func (s *Session) SetOut() {
	s.Out = s.Cur
	if s.In >= s.Out {
		s.In = 0
	}
}

// ErrEndBeforeStart は、終了が開始より後でないときに区間を足そうとした。
var ErrEndBeforeStart = errors.New("end before start")

// AddSeg は、いまの選択範囲を区間リストに足す。
func (s *Session) AddSeg() error {
	if s.Out <= s.In {
		return ErrEndBeforeStart
	}
	s.Segs = append(s.Segs, [2]int{s.In, s.Out})
	return nil
}

// DelSeg は、区間リストの i 番目を消す。
func (s *Session) DelSeg(i int) {
	if i >= 0 && i < len(s.Segs) {
		s.Segs = append(s.Segs[:i], s.Segs[i+1:]...)
	}
}

// ModeChange は、区間があるときにモードを切り替える方法。
type ModeChange int

const (
	ModeInvert ModeChange = iota // 区間を反転する
	ModeClear                    // 区間を消す
)

// SetMode は「残す区間」「消す区間」を切り替える。
// 仕様: docs/spec/remove-mode.md#モードの切り替え
func (s *Session) SetMode(remove bool, how ModeChange) {
	if remove == s.Remove {
		return
	}
	if how == ModeInvert {
		s.Segs = core.Complement(s.Segs, 0, s.End())
	} else {
		s.Segs = nil
	}
	s.Remove = remove
}

// ExportRanges は、書き出す範囲を位置の番号の組で返す。区間リストが空なら、いまの選択範囲を使う。
// 「消す区間」モードでは、全体から消す区間を除いた残りを時刻順に返す。
// 仕様: docs/spec/gui.md#書き出し
// 仕様: docs/spec/remove-mode.md#書き出し
func (s *Session) ExportRanges() [][2]int {
	list := s.Segs
	if len(list) == 0 && s.Out > s.In {
		list = [][2]int{{s.In, s.Out}}
	}
	if s.Remove {
		return core.Complement(list, 0, s.End())
	}
	return list
}

// SizeOf は、位置の区間のおおよその大きさ（バイト）。
func (s *Session) SizeOf(a, b int) int64 {
	return (s.PosPkt(b) - s.PosPkt(a)) * int64(s.Info.PSize)
}

// SmartReason は、スマートカットを使えないときの理由（使えるなら ""）。
// 仕様: docs/spec/smart-cut.md#対応する映像
func (s *Session) SmartReason(ffmpeg string) string {
	if err := smartcut.SmartSupported(s.Info); err != nil {
		return err.Error()
	}
	if ffmpeg == "" {
		return i18n.T("err.no_ffmpeg_smart")
	}
	return ""
}

// SetSmart はスマートカットを切り替える。オンにするには、先に Frames を読んでおく。
// オンにするときは位置をフレームの番号に直す。オフにするときは、位置をキーフレームに合わせる
// （残す区間は外側、消す区間は内側へ。本編を欠けさせないため）。
// 仕様: docs/spec/smart-cut.md#有効化と位置の指定
func (s *Session) SetSmart(on bool) {
	if on == s.Smart || s.Frames == nil {
		return
	}
	if on {
		s.toFrames()
	} else {
		s.toKeyframes()
	}
	s.Smart = on
}

func (s *Session) keyFrameOf(i int) int {
	if i >= len(s.Bounds)-1 {
		return s.Frames.Len()
	}
	return s.Frames.Nearest(s.Bounds[i].T)
}

func (s *Session) toFrames() {
	for k := range s.Segs {
		s.Segs[k] = [2]int{s.keyFrameOf(s.Segs[k][0]), s.keyFrameOf(s.Segs[k][1])}
	}
	s.Cur, s.In, s.Out = s.keyFrameOf(s.Cur), s.keyFrameOf(s.In), s.keyFrameOf(s.Out)
}

func (s *Session) nearestBound(t float64) int {
	k := sort.Search(len(s.Bounds), func(i int) bool { return s.Bounds[i].T >= t-0.0005 })
	return min(k, len(s.Bounds)-1)
}

func (s *Session) toKeyframes() {
	fr, last := s.Frames, len(s.Bounds)-1
	before := func(d int) int { // d 以前のキーフレームの境界
		if d >= fr.Len() {
			return last
		}
		return s.nearestBound(fr.Time(fr.KeyAtOrBefore(d)))
	}
	after := func(d int) int { // d 以降のキーフレームの境界
		k := fr.KeyAtOrAfter(d)
		if k >= fr.Len() {
			return last
		}
		return s.nearestBound(fr.Time(k))
	}
	var segs [][2]int
	for _, g := range s.Segs {
		r := [2]int{before(g[0]), after(g[1])}
		if s.Remove {
			r = [2]int{after(g[0]), before(g[1])}
		}
		if r[1] > r[0] {
			segs = append(segs, r)
		}
	}
	s.Segs = segs
	s.Cur = s.nearestBound(fr.Time(s.Cur))
	s.In, s.Out = before(s.In), after(s.Out)
	if s.Out <= s.In {
		s.In, s.Out = 0, last
	}
}

// StripPositions は、サムネイル一覧に並べる位置（空の枠は -1）。
// 仕様: docs/spec/preview.md#サムネイル一覧
func (s *Session) StripPositions() []int {
	prev, next := s.stripNav()
	return ThumbStrip(s.Cur, s.End(), max(s.Side, 1), prev, next)
}

// PlayStrip は、再生中に時刻 t を再生しているときのサムネイル一覧（滑らかに流すための情報つき）。
// t の直前のキーフレームを中心にする。
// 仕様: docs/spec/playback.md#再生と停止
func (s *Session) PlayStrip(t float64) Slide {
	c := PosAtOrBefore(s.PosCount(), s.PosT, t)
	if s.SmartOn() {
		c = s.Frames.KeyAtOrBefore(c)
	}
	prev, next := s.stripNav()
	return SlideStrip(c, s.End(), max(s.Side, 1), prev, next, s.PosT)
}

// stripNav は、一覧の前後のキーフレームをたどる関数（空なら -1）。
func (s *Session) stripNav() (prev, next func(int) int) {
	prev = func(i int) int { return i - 1 } // キーフレームの境界の番号は、そのままキーフレームの順
	next = func(i int) int { return i + 1 }
	if s.SmartOn() {
		prev = func(i int) int {
			if i <= 0 {
				return -1
			}
			if k := s.Frames.KeyAtOrBefore(i - 1); s.Frames.IsKey(k) {
				return k
			}
			return -1
		}
		next = func(i int) int { return s.Frames.KeyAtOrAfter(i + 1) }
	}
	return prev, next
}

// FrameArgs は、位置 i の静止画を幅 wd で取り出す ffmpeg の引数。
// 仕様: docs/spec/preview.md#現在位置のプレビュー
func (s *Session) FrameArgs(i, wd int) []string {
	if s.SmartOn() {
		d := min(i, s.Frames.Len()-1) // 末尾では最後のフレーム
		return PreviewFrameArgs(s.Info.Path, s.Frames.Time(d), s.Frames.Disp[d].PTS%(1<<33), wd)
	}
	t := s.Bounds[i].T
	if i == len(s.Bounds)-1 {
		t -= 0.2 // 末尾では最後のフレームのあたり
	} else {
		t += 0.05
	}
	return PreviewArgs(s.Info.Path, max(t, 0), wd)
}

// PosText は、現在位置の表示（時刻と、キーフレーム / フレームの番号）。
// 仕様: docs/spec/gui.md#位置の移動すべてキーフレーム単位
func (s *Session) PosText() string {
	txt := core.FmtTime(s.PosT(s.Cur))
	switch {
	case s.Cur == s.End():
		txt += "   " + i18n.T("pos.end")
	case s.SmartOn():
		txt += "   " + i18n.T("pos.frame", s.Cur+1, s.Frames.Len()) + "   " + s.KeyOffsetText(s.Cur)
	default:
		txt += "   " + i18n.T("pos.keyframe", s.Cur+1, len(s.Info.Keyframes))
	}
	return txt
}

// KeyOffsetText は、位置 d の、直前のキーフレームとのずれ。
// 仕様: docs/spec/smart-cut.md#ずれと作り直す範囲の表示
func (s *Session) KeyOffsetText(d int) string {
	if s.Frames.IsKey(d) {
		return i18n.T("smart.on_key")
	}
	k := s.Frames.KeyAtOrBefore(d)
	return i18n.T("smart.key_offset", fmt.Sprintf("%.3f", s.Frames.Time(d)-s.Frames.Time(k)), d-k)
}

// SegText は、区間リストの 1 行。
func (s *Session) SegText(n int) string {
	g := s.Segs[n]
	ta, tb := s.PosT(g[0]), s.PosT(g[1])
	return i18n.T("list.item", n+1, core.FmtTime(ta), core.FmtTime(tb), core.FmtTime(tb-ta), core.FmtSize(s.SizeOf(g[0], g[1])))
}

// RebuildText は、スマートカットで作り直す部分の合計の長さと割合（オフなら ""）。
func (s *Session) RebuildText() string {
	if !s.SmartOn() {
		return ""
	}
	var n, total int
	for _, r := range s.ExportRanges() {
		n += s.Frames.RebuildEstimate(r[0], r[1])
		total += r[1] - r[0]
	}
	if total == 0 {
		return ""
	}
	sec := float64(n) * float64(s.Frames.FrameDur) / 90000
	return i18n.T("smart.rebuild", fmt.Sprintf("%.2f", sec), fmt.Sprintf("%.1f", 100*float64(n)/float64(total)))
}

// InfoText は、録画の形式・長さなどの 1 行の説明。size は元ファイルの大きさ。
func (s *Session) InfoText(size int64) string {
	fm := "TS(188byte)"
	if s.Info.PSize == 192 {
		fm = "M2TS(192byte)"
	}
	return i18n.T("info.summary", fm, s.Info.CodecName(), fmt.Sprintf("%X", s.Info.VideoPID), core.FmtTime(s.Info.Duration),
		len(s.Info.Keyframes), core.FmtSize(size))
}

// Job は、書き出す 1 つのファイルと、その中の位置の区間。
type Job struct {
	Out  string
	Segs [][2]int
}

// PlanJobs は、保存先 out と書き出し方から、書き出すファイルを決める。
// 区間ごとに別ファイルなら、<名前>_001.<拡張子> のように番号を付ける。
// 仕様: docs/spec/gui.md#書き出し
func PlanJobs(out string, ranges [][2]int, join bool) []Job {
	if len(ranges) == 1 || join {
		return []Job{{out, ranges}}
	}
	ext := filepath.Ext(out)
	stem := strings.TrimSuffix(out, ext)
	var jobs []Job
	for i, r := range ranges {
		jobs = append(jobs, Job{fmt.Sprintf("%s_%03d%s", stem, i+1, ext), [][2]int{r}})
	}
	return jobs
}

// Project は、いまの状態をプロジェクトにする（出力の設定は呼ぶ側で入れる）。
// 仕様: docs/spec/project-file.md#保存する内容
func (s *Session) Project() *project.Project {
	p := &project.Project{Mode: project.ModeKeep, Smart: s.SmartOn()}
	if s.Remove {
		p.Mode = project.ModeRemove
	}
	for _, g := range s.Segs {
		if p.Smart {
			p.Segments = append(p.Segments, project.NewFrameSegment(s.Frames, g[0], g[1]))
		} else {
			p.Segments = append(p.Segments, project.NewSegment(s.Bounds, g[0], g[1]))
		}
	}
	return p
}

// ApplyProject は、プロジェクトの区間とモードを戻す。スマートカットのプロジェクトなら、先に Frames を読んでおく。
// 仕様: docs/spec/project-file.md#読み込み
func (s *Session) ApplyProject(p *project.Project) {
	s.Remove = p.Mode == project.ModeRemove
	if p.Smart && s.Frames != nil {
		s.Smart = true
		s.Segs = p.FrameRanges(s.Frames)
	} else {
		s.Smart = false
		s.Segs = p.BoundaryRanges(s.Bounds)
	}
	s.Cur, s.In, s.Out = 0, 0, s.End()
}

// TimeRanges は、位置の区間を時刻の区間に直す（MP4 変換に使う）。
func (s *Session) TimeRanges(idx [][2]int) []core.TimeRange {
	var out []core.TimeRange
	for _, r := range idx {
		out = append(out, core.TimeRange{Start: s.PosT(r[0]), End: s.PosT(r[1])})
	}
	return out
}

// PktRanges は、キーフレームの境界の区間を、パケットの区間に直す（無劣化の書き出しに使う）。
func (s *Session) PktRanges(idx [][2]int) [][2]int64 {
	var out [][2]int64
	for _, r := range idx {
		out = append(out, [2]int64{s.Bounds[r[0]].Pkt, s.Bounds[r[1]].Pkt})
	}
	return out
}

// SelText は、選択範囲の行（開始・終了・長さ・大きさ。消す区間なら残る部分、スマートカットなら作り直す量も）。
// 仕様: docs/spec/gui.md#範囲と区間
// 仕様: docs/spec/remove-mode.md#表示
func (s *Session) SelText() string {
	ta, tb := s.PosT(s.In), s.PosT(s.Out)
	sa, sb := core.FmtTime(ta), core.FmtTime(tb)
	if s.SmartOn() {
		// 仕様: docs/spec/smart-cut.md#ずれと作り直す範囲の表示
		sa += "（" + s.KeyOffsetText(s.In) + "）"
		sb += "（" + s.KeyOffsetText(s.Out) + "）"
	}
	sel := i18n.T("sel.range", sa, sb, core.FmtTime(tb-ta), core.FmtSize(s.SizeOf(s.In, s.Out)))
	if s.Remove {
		var dur float64
		var size int64
		for _, r := range s.ExportRanges() {
			dur += s.PosT(r[1]) - s.PosT(r[0])
			size += s.SizeOf(r[0], r[1])
		}
		sel += "    " + i18n.T("sel.remaining", core.FmtTime(dur), core.FmtSize(size))
	}
	if r := s.RebuildText(); r != "" {
		sel += "    " + r
	}
	return sel
}

// ------------------------------------------------------------------
// 字幕（仕様: docs/spec/captions.md）
// ------------------------------------------------------------------

// CaptionIndex は、現在位置の時刻に表示されている字幕の番号（無ければ -1）。
// 仕様: docs/spec/captions.md#プレビューに重ねる
func (s *Session) CaptionIndex() int {
	return captions.CaptionAt(s.Captions, s.PosT(s.Cur))
}

// FilterCaptions は、query を含む字幕の番号（query が空ならすべて）。
// 大文字・小文字、全角・半角、ひらがな・カタカナの違いは区別しない。
// 仕様: docs/spec/captions.md#字幕の一覧から移動
func (s *Session) FilterCaptions(query string) []int {
	q := strings.TrimSpace(captions.FoldForSearch(query))
	var out []int
	for i, c := range s.Captions {
		if q == "" || strings.Contains(captions.FoldForSearch(c.Text), q) {
			out = append(out, i)
		}
	}
	return out
}

// GoToCaption は、字幕 i を選んだときの位置（CaptionPos）へ移る。
// 仕様: docs/spec/captions.md#字幕の一覧から移動
func (s *Session) GoToCaption(i int) {
	if i >= 0 && i < len(s.Captions) {
		s.GoTo(CaptionPos(s.Captions[i], s.PosCount(), s.PosT, s.NearestPos))
	}
}

// StepCaption は、↑（dir < 0）/ ↓（dir > 0）で、前 / 次の字幕の位置（CaptionPos）へ移る。移れたら true。
// ↓ は、いまの時刻より後に始まる最初の字幕へ。↑ は、いまの字幕の始まりにいればその 1 つ前の字幕へ、
// 字幕の途中や字幕の無い所にいれば、直前に始まった字幕の始まりへ（動画プレーヤーの「前へ」と同じ）。
// 仕様: docs/spec/captions.md#字幕の一覧から移動
func (s *Session) StepCaption(dir int) bool {
	t := s.PosT(s.Cur)
	k := sort.Search(len(s.Captions), func(i int) bool { return s.Captions[i].Start > t }) - 1 // t 以前に始まった最後の字幕
	target := k + 1
	if dir < 0 {
		target = k
		if k >= 0 && CaptionPos(s.Captions[k], s.PosCount(), s.PosT, s.NearestPos) == s.Cur {
			target = k - 1
		}
	}
	if target < 0 || target >= len(s.Captions) {
		return false
	}
	s.GoToCaption(target)
	return true
}

// CaptionPos は、字幕 c を選んだときに移る位置。開始時刻以降で最初の位置が、その字幕の表示中
// （終わりの時刻より前）にあればそこ。無ければ、開始時刻に最も近い位置。
// 開始時刻に最も近い位置は、開始の少し前（前の字幕の表示中）になることが多く、選んだ字幕と
// 強調・プレビューの字幕が食い違うため。
// 仕様: docs/spec/captions.md#字幕の一覧から移動
func CaptionPos(c captions.Caption, n int, posT func(int) float64, nearest func(float64) int) int {
	if i := sort.Search(n, func(i int) bool { return posT(i) >= c.Start }); i < n && posT(i) < c.End {
		return i
	}
	return nearest(c.Start)
}

// PosAtOrBefore は、時刻 t 以前で最後の位置（無ければ 0）。
func PosAtOrBefore(n int, posT func(int) float64, t float64) int {
	return max(sort.Search(n, func(i int) bool { return posT(i) > t })-1, 0)
}

// CaptionLine は、字幕の一覧の 1 行（開始時刻と、改行を空白にした本文）。
func (s *Session) CaptionLine(i int) string {
	c := s.Captions[i]
	return core.FmtTime(c.Start) + "  " + strings.ReplaceAll(c.Text, "\n", " ")
}
