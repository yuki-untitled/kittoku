package project

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/yuki-untitled/kittoku/core"
	"github.com/yuki-untitled/kittoku/core/smartcut"
	"github.com/yuki-untitled/kittoku/i18n"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// ProjectFormat は、この kittoku が書き出し・読み込みできるプロジェクトファイルの形式の版。
// スマートカット（フレーム単位の位置）を使うプロジェクトは 2、使わなければ 1 で保存する
// （古い kittoku が、フレーム単位の位置を黙ってキーフレームに丸めないように）。
// 仕様: docs/spec/project-file.md#ファイル形式
const ProjectFormat = 2

// ProjectExt はプロジェクトファイルの拡張子。
const ProjectExt = ".ktk"

// ErrProjectTooNew は、新しい kittoku で保存された、読めない形式のプロジェクトファイルを表す。
var ErrProjectTooNew = i18n.Err("err.project_too_new")

// Project はプロジェクトファイルの中身。
// 仕様: docs/spec/project-file.md#保存する内容
type Project struct {
	Format   int              `json:"format"`
	App      string           `json:"app"`
	Source   ProjectSource    `json:"source"`
	Mode     string           `json:"mode"`            // "keep"（残す区間）または "remove"（消す区間）
	Smart    bool             `json:"smart,omitempty"` // スマートカット（区間はフレーム単位）
	Segments []ProjectSegment `json:"segments"`
	Output   ProjectOutput    `json:"output"`
}

// ProjectSource は元ファイルの場所と照合情報。
type ProjectSource struct {
	Path        string `json:"path"`     // プロジェクトファイルからの相対パス
	AbsPath     string `json:"abs_path"` // 絶対パス
	Size        int64  `json:"size"`
	Fingerprint string `json:"fingerprint"`
}

// ProjectSegment は区間 1 つ。時刻は人が読むため、パケット位置は正確に戻すために持つ。
type ProjectSegment struct {
	Start    string `json:"start"` // 時:分:秒.ミリ秒
	End      string `json:"end"`
	StartPkt int64  `json:"start_packet"`
	EndPkt   int64  `json:"end_packet"`
	// スマートカットのときの、表示の順番のフレームの番号（[StartFrame, EndFrame)）
	StartFrame *int `json:"start_frame,omitempty"`
	EndFrame   *int `json:"end_frame,omitempty"`
}

// ProjectOutput は出力の設定。
type ProjectOutput struct {
	Format string `json:"format"` // same / ts / m2ts / mts / mp4-remux / mp4
	Join   bool   `json:"join"`
	// MP4 に変換するときの設定（かんたん設定）。仕様: docs/spec/convert.md
	Codec   string `json:"codec,omitempty"`   // h264 / hevc / av1
	Quality string `json:"quality,omitempty"` // high / standard / small
	HD720   bool   `json:"hd720,omitempty"`
}

const (
	ModeKeep   = "keep"
	ModeRemove = "remove"
)

// fpChunk は、識別情報を作るのに読む先頭と末尾の大きさ。録画全体を読まずに済むようにする。
const fpChunk = 1 << 20

// Fingerprint は、ファイルのサイズと、先頭・末尾の内容から作った識別情報を返す。
// 仕様: docs/spec/project-file.md#保存する内容
func Fingerprint(path string) (int64, string, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, "", err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return 0, "", err
	}
	size := st.Size()
	h := sha256.New()
	fmt.Fprintf(h, "%d\n", size)
	if _, err := io.Copy(h, io.NewSectionReader(f, 0, min(size, fpChunk))); err != nil {
		return 0, "", err
	}
	if size > fpChunk {
		off := max(size-fpChunk, fpChunk)
		if _, err := io.Copy(h, io.NewSectionReader(f, off, size-off)); err != nil {
			return 0, "", err
		}
	}
	return size, "sha256:" + hex.EncodeToString(h.Sum(nil)), nil
}

// NewFrameSegment は、スマートカットの区間（表示の順番のフレーム [s, e)）を作る。
func NewFrameSegment(fr *smartcut.Frames, s, e int) ProjectSegment {
	seg := ProjectSegment{Start: core.FmtTime(fr.Time(s)), End: core.FmtTime(fr.Time(e)), StartFrame: &s, EndFrame: &e}
	seg.StartPkt, seg.EndPkt = -1, -1
	return seg
}

// FrameRanges は、スマートカットの区間を、フレームの番号の組に戻す。フレームの番号が無い・範囲外なら、時刻に最も近いフレームを使う。
func (p *Project) FrameRanges(fr *smartcut.Frames) [][2]int {
	var out [][2]int
	for _, s := range p.Segments {
		var a, b int
		if s.StartFrame != nil && s.EndFrame != nil && *s.StartFrame >= 0 && *s.EndFrame <= fr.Len() {
			a, b = *s.StartFrame, *s.EndFrame
		} else {
			t0, e0 := ParseTime(s.Start)
			t1, e1 := ParseTime(s.End)
			if e0 != nil || e1 != nil {
				continue
			}
			a, b = fr.Nearest(t0), fr.Nearest(t1)
		}
		if b > a {
			out = append(out, [2]int{a, b})
		}
	}
	return out
}

// NewSegment は、境界 b[i]〜b[j] の区間を作る。
func NewSegment(b []core.KF, i, j int) ProjectSegment {
	return ProjectSegment{Start: core.FmtTime(b[i].T), End: core.FmtTime(b[j].T), StartPkt: b[i].Pkt, EndPkt: b[j].Pkt}
}

// SaveProject は p を projPath に書き出す。元ファイル srcPath の場所と照合情報は、ここで記録し直す。
// 書き出しの途中で失敗しても、前のファイルを壊さない。
// 仕様: docs/spec/project-file.md#保存
func SaveProject(projPath, srcPath string, p *Project) error {
	absProj, err := filepath.Abs(projPath)
	if err != nil {
		return err
	}
	absSrc, err := filepath.Abs(srcPath)
	if err != nil {
		return err
	}
	size, fp, err := Fingerprint(absSrc)
	if err != nil {
		return err
	}
	p.Format, p.App = 1, "kittoku "+core.Version
	if p.Smart {
		p.Format = 2
	}
	p.Source = ProjectSource{AbsPath: absSrc, Size: size, Fingerprint: fp}
	if rel, err := filepath.Rel(filepath.Dir(absProj), absSrc); err == nil {
		p.Source.Path = filepath.ToSlash(rel)
	}
	if p.Segments == nil {
		p.Segments = []ProjectSegment{}
	}
	d, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	tmp := absProj + ".part"
	if err := os.WriteFile(tmp, append(d, '\n'), 0o644); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, absProj); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// LoadProject はプロジェクトファイルを読む。新しい形式なら ErrProjectTooNew を返す。
// 仕様: docs/spec/project-file.md#読み込み
func LoadProject(projPath string) (*Project, error) {
	d, err := os.ReadFile(projPath)
	if err != nil {
		return nil, err
	}
	var head struct {
		Format int `json:"format"`
	}
	if err := json.Unmarshal(d, &head); err != nil {
		return nil, i18n.Wrap(err, "err.project_read")
	}
	if head.Format > ProjectFormat {
		return nil, ErrProjectTooNew
	}
	if head.Format < 1 {
		return nil, i18n.Err("err.project_no_format")
	}
	var p Project
	if err := json.Unmarshal(d, &p); err != nil {
		return nil, i18n.Wrap(err, "err.project_read")
	}
	if p.Mode != ModeRemove {
		p.Mode = ModeKeep
	}
	return &p, nil
}

// FindSource は元ファイルを、プロジェクトファイルからの相対パス → 絶対パスの順に探す。見つからなければ "" を返す。
// 仕様: docs/spec/project-file.md#読み込み
func (p *Project) FindSource(projPath string) string {
	var cands []string
	if p.Source.Path != "" {
		if absProj, err := filepath.Abs(projPath); err == nil {
			cands = append(cands, filepath.Join(filepath.Dir(absProj), filepath.FromSlash(p.Source.Path)))
		}
	}
	if p.Source.AbsPath != "" {
		cands = append(cands, p.Source.AbsPath)
	}
	for _, c := range cands {
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			return c
		}
	}
	return ""
}

// SourceMatches は、srcPath が保存したときの元ファイルと同じかどうかを返す。
// 仕様: docs/spec/project-file.md#読み込み
func (p *Project) SourceMatches(srcPath string) (bool, error) {
	size, fp, err := Fingerprint(srcPath)
	if err != nil {
		return false, err
	}
	return size == p.Source.Size && fp == p.Source.Fingerprint, nil
}

// BoundaryRanges は、区間を境界 b の番号の組に戻す。パケット位置が境界と一致すればそれを使い、
// 一致しなければ（元ファイルが違うときや、手で時刻を書き換えたとき）時刻に最も近い境界を使う。
// 長さが 0 以下になった区間は捨てる。
func (p *Project) BoundaryRanges(b []core.KF) [][2]int {
	var out [][2]int
	for _, s := range p.Segments {
		i := boundaryIndex(b, s.StartPkt, s.Start)
		j := boundaryIndex(b, s.EndPkt, s.End)
		if i >= 0 && j > i {
			out = append(out, [2]int{i, j})
		}
	}
	return out
}

func boundaryIndex(b []core.KF, pkt int64, t string) int {
	if len(b) == 0 {
		return -1
	}
	k := sort.Search(len(b), func(i int) bool { return b[i].Pkt >= pkt })
	if k < len(b) && b[k].Pkt == pkt {
		return k
	}
	sec, err := ParseTime(t)
	if err != nil {
		return -1
	}
	best := 0
	for i := range b {
		if abs(b[i].T-sec) < abs(b[best].T-sec) {
			best = i
		}
	}
	return best
}

func abs(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}

// ParseTime は、秒（"125.5"）または 時:分:秒.ミリ秒（"0:02:05.500"、"2:05.5"）を秒に直す。
// 仕様: docs/spec/cli.md#cut-の指定
func ParseTime(s string) (float64, error) {
	s = strings.TrimSpace(s)
	parts := strings.Split(s, ":")
	if s == "" || len(parts) > 3 {
		return 0, i18n.Err("err.time_format", strconv.Quote(s))
	}
	var total float64
	for i, part := range parts {
		v, err := strconv.ParseFloat(part, 64)
		if err != nil || v < 0 || (i > 0 && v >= 60) || (i < len(parts)-1 && strings.Contains(part, ".")) {
			return 0, i18n.Err("err.time_format", strconv.Quote(s))
		}
		total = total*60 + v
	}
	return total, nil
}
