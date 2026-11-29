package main

// サムネイル一覧（Windows 版）: プレビューの下に、現在位置と前後のキーフレームを 7 枚並べる。
// 仕様: docs/spec/preview.md#サムネイル一覧

import (
	"context"
	"time"
	"unsafe"

	"github.com/yuki-untitled/kittoku/i18n"
	"github.com/yuki-untitled/kittoku/internal/editor"
)

// stripKey は、取得したサムネイルの鍵。位置の番号の意味はスマートカットのオン・オフで変わるため、両方で区別する。
type stripKey struct {
	smart bool
	pos   int
}

const stripCacheMax = 300

// stripPositions は、いま一覧に並べる位置（空の枠は -1）。
func (a *App) stripPositions() []int {
	if !a.need() {
		return editor.ThumbStrip(0, 0, nil, nil)
	}
	end := a.posCount() - 1
	prev := func(i int) int { return i - 1 } // キーフレームの境界の番号は、そのままキーフレームの順
	next := func(i int) int { return i + 1 }
	if a.smart && a.fr != nil {
		prev = func(i int) int {
			if i <= 0 {
				return -1
			}
			if k := a.fr.KeyAtOrBefore(i - 1); a.fr.IsKey(k) {
				return k
			}
			return -1
		}
		next = func(i int) int { return a.fr.KeyAtOrAfter(i + 1) }
	}
	return editor.ThumbStrip(a.cur, end, prev, next)
}

// frameArgs は、位置 i の静止画を取り出す ffmpeg の引数を作る関数。
func (a *App) frameArgs(i int) func(path string, wd int) []string {
	if a.smart && a.fr != nil {
		d := min(i, a.fr.Len()-1) // 末尾では最後のフレーム
		pts, t := a.fr.Disp[d].PTS%(1<<33), a.fr.Time(d)
		return func(path string, wd int) []string { return editor.PreviewFrameArgs(path, t, pts, wd) }
	}
	t := a.bounds[i].T
	if i == len(a.bounds)-1 {
		t -= 0.2 // 末尾では最後のフレームのあたり
	} else {
		t += 0.05
	}
	t = max(t, 0)
	return func(path string, wd int) []string { return editor.PreviewArgs(path, t, wd) }
}

// grab は、ffmpeg で静止画を 1 枚取り出す（失敗したら nil）。
func grab(ff, path string, args []string) *thumbImg {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	out, err := hiddenCmd(ctx, ff, args...).Output()
	if err != nil {
		return nil
	}
	return decodePPM(out)
}

// startStrip は、一覧のうちまだ取得していないサムネイルを、1 枚ずつ取得する。
// 現在位置のプレビューを取得したあとに呼ぶ。位置が動いたら（stripSeq が変わったら）、残りの取得はやめる。
func (a *App) startStrip() {
	if !a.showThumbs || a.ffmpeg == "" || !a.need() {
		return
	}
	a.stripSeq++
	seq := a.stripSeq
	if len(a.stripImgs) > stripCacheMax {
		a.stripImgs = map[stripKey]*thumbImg{}
	}
	type job struct {
		key  stripKey
		args []string
	}
	var jobs []job
	wd := a.S(192)
	for _, p := range a.stripPositions() {
		k := stripKey{a.smart, p}
		if _, ok := a.stripImgs[k]; p >= 0 && !ok {
			jobs = append(jobs, job{k, a.frameArgs(p)(a.info.Path, wd)})
		}
	}
	if len(jobs) == 0 {
		return
	}
	path, ff := a.info.Path, a.ffmpeg
	go func() {
		for _, j := range jobs {
			cont := make(chan bool, 1)
			a.post(func() { cont <- seq == a.stripSeq })
			if !<-cont {
				return
			}
			img := grab(ff, path, j.args)
			a.post(func() {
				if a.info != nil && a.info.Path == path {
					a.stripImgs[j.key] = img // 失敗した位置も nil で覚え、取り直さない
					call(pInvalidateRect, a.hwnd, uintptr(unsafe.Pointer(&a.rcStrip)), 0)
				}
			})
		}
	}()
}

// stripCell は、一覧の k 番目の枠。
func (a *App) stripCell(k int) RECT {
	r := a.rcStrip
	gap := a.S(6)
	n := len(editor.ThumbStrip(0, 0, nil, nil))
	cw := (int(r.Right-r.Left) - gap*(n-1)) / n
	x := int(r.Left) + k*(cw+gap)
	return RECT{int32(x), r.Top, int32(x + cw), r.Bottom}
}

func (a *App) drawStrip(dc uintptr) {
	if !a.showThumbs || a.rcStrip.Bottom <= a.rcStrip.Top {
		return
	}
	if a.info != nil && a.ffmpeg == "" {
		call(pSelectObject, dc, a.font)
		call(pSetTextColor, dc, rgb(90, 90, 90))
		drawText(dc, i18n.T("preview.no_ffmpeg"), a.rcStrip, dtCenter|dtVCenter|dtSingleLine|dtEndEllipsis|dtNoPrefix)
		return
	}
	for k, p := range a.stripPositions() {
		c := a.stripCell(k)
		fillRect(dc, int(c.Left), int(c.Top), int(c.Right), int(c.Bottom), rgb(60, 60, 60))
		if p < 0 {
			continue // 空の枠
		}
		pad := a.S(3)
		in := RECT{c.Left + int32(pad), c.Top + int32(pad), c.Right - int32(pad), c.Bottom - int32(pad)}
		fillRect(dc, int(in.Left), int(in.Top), int(in.Right), int(in.Bottom), rgb(17, 17, 17))
		if img := a.stripImgs[stripKey{a.smart, p}]; img != nil {
			drawImage(dc, img, in)
		}
		if k == editor.StripSide { // 現在位置は枠で強調する
			b := int32(pad)
			col := rgb(224, 154, 0)
			fillRect(dc, int(c.Left), int(c.Top), int(c.Right), int(c.Top+b), col)
			fillRect(dc, int(c.Left), int(c.Bottom-b), int(c.Right), int(c.Bottom), col)
			fillRect(dc, int(c.Left), int(c.Top), int(c.Left+b), int(c.Bottom), col)
			fillRect(dc, int(c.Right-b), int(c.Top), int(c.Right), int(c.Bottom), col)
		}
	}
}

// drawImage は、縦横比を保って r の中央に描く。
func drawImage(dc uintptr, img *thumbImg, r RECT) {
	pw, ph := int(r.Right-r.Left), int(r.Bottom-r.Top)
	if img.w <= 0 || pw <= 0 || ph <= 0 {
		return
	}
	sc := min(float64(pw)/float64(img.w), float64(ph)/float64(img.h))
	dw, dh := int(float64(img.w)*sc), int(float64(img.h)*sc)
	bi := BITMAPINFOHEADER{Size: 40, Width: int32(img.w), Height: -int32(img.h), Planes: 1, BitCount: 24}
	call(pSetStretchBltMode, dc, 4)
	call(pStretchDIBits, dc, uintptr(int(r.Left)+(pw-dw)/2), uintptr(int(r.Top)+(ph-dh)/2), uintptr(dw), uintptr(dh),
		0, 0, uintptr(img.w), uintptr(img.h),
		uintptr(unsafe.Pointer(&img.bgr[0])), uintptr(unsafe.Pointer(&bi)), 0, srcCopy)
}

// stripClick は、一覧のサムネイルをクリックしたとき、その位置へ移る（一覧の上なら true）。
func (a *App) stripClick(x, y int) bool {
	if !a.showThumbs || !a.need() || y < int(a.rcStrip.Top) || y > int(a.rcStrip.Bottom) {
		return false
	}
	for k, p := range a.stripPositions() {
		if c := a.stripCell(k); x >= int(c.Left) && x < int(c.Right) && p >= 0 {
			a.goTo(p)
			return true
		}
	}
	return true
}

// toggleThumbs は、一覧の表示・非表示を切り替え、次に起動したときのために保存する。
func (a *App) toggleThumbs() {
	a.showThumbs = !a.showThumbs
	s := loadSettings()
	s.HideThumbs = !a.showThumbs
	saveSettings(s)
	a.createMenu()
	a.relayout()
	a.startStrip()
}
