package main

// サムネイル一覧（Windows 版）: プレビューの下に、現在位置と前後のキーフレームを、映像の縦横比の枠で幅に入るだけ並べる。
// 仕様: docs/spec/preview.md#サムネイル一覧

import (
	"context"
	"math"
	"sort"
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

// stripPositions は、いま一覧に並べる位置（空の枠は -1）。中心は現在位置。
// 再生中は、再生している時刻の直前のキーフレームを中心にする（キーフレームを越えるたびに 1 つずつ進む）。
// 仕様: docs/spec/playback.md#再生と停止
func (a *App) stripPositions() []int {
	if !a.need() {
		return editor.ThumbStrip(0, 0, a.stripSide(), nil, nil)
	}
	a.s.Side = a.stripSide()
	if a.play != nil {
		return a.s.PlayStrip(a.playT).Pos
	}
	return a.s.StripPositions()
}

// playSlide は、再生中の一覧を滑らかに流すための情報（右から入ってくる 1 枚と、ずらす量）。
// 仕様: docs/spec/playback.md#再生と停止
func (a *App) playSlide() editor.Slide {
	a.s.Side = a.stripSide()
	return a.s.PlayStrip(a.playT)
}

// stripCenter は、一覧の中心の位置（再生中は、再生している時刻の直前のキーフレーム）。
func (a *App) stripCenter() int {
	if a.play == nil {
		return a.s.Cur
	}
	sl := a.playSlide()
	return sl.Pos[len(sl.Pos)/2]
}

// videoAspect は、映像の表示の縦横比（幅 / 高さ）。プレビューを取得するまでは 16:9 とみなす。
func (a *App) videoAspect() float64 {
	if a.thumb != nil && a.thumb.w > 0 && a.thumb.h > 0 {
		return float64(a.thumb.w) / float64(a.thumb.h)
	}
	return 16.0 / 9
}

// stripSide は、一覧の幅に入るだけ並べたときの、現在位置の片側の枚数。
func (a *App) stripSide() int {
	r := a.rcStrip
	return editor.StripSide(float64(r.Right-r.Left), float64(r.Bottom-r.Top), a.videoAspect(), float64(a.S(6)))
}

// frameArgs は、位置 i の静止画を取り出す ffmpeg の引数を作る関数。
func (a *App) frameArgs(i int) func(path string, wd int) []string {
	s := a.s
	return func(_ string, wd int) []string { return s.FrameArgs(i, wd) } // Mac 版と同じ取り出し方（editor）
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
	wd := max(160, int(float64(a.rcStrip.Bottom-a.rcStrip.Top)*a.videoAspect()))
	ps := a.stripPositions()
	mid := len(ps) / 2
	order := make([]int, len(ps)) // 中央から外側の順に取得する（再生中に一覧が進んでも、中央が先に出る）
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(x, y int) bool { return max(order[x]-mid, mid-order[x]) < max(order[y]-mid, mid-order[y]) })
	if a.play != nil { // 再生中は、右から入ってくる 1 枚も取得する
		ps = append(ps, a.playSlide().After)
		order = append(order, len(ps)-1)
	}
	for _, i := range order {
		p := ps[i]
		k := stripKey{a.smartOn(), p}
		if _, ok := a.stripImgs[k]; p >= 0 && !ok {
			jobs = append(jobs, job{k, a.frameArgs(p)(a.s.Info.Path, wd)})
		}
	}
	if len(jobs) == 0 {
		return
	}
	path, ff := a.s.Info.Path, a.ffmpeg
	go func() {
		for _, j := range jobs {
			cont := make(chan bool, 1)
			a.post(func() { cont <- seq == a.stripSeq })
			if !<-cont {
				return
			}
			img := grab(ff, path, j.args)
			a.post(func() {
				if a.s != nil && a.s.Info.Path == path {
					a.stripImgs[j.key] = img // 失敗した位置も nil で覚え、取り直さない
					call(pInvalidateRect, a.hwnd, uintptr(unsafe.Pointer(&a.rcStrip)), 0)
				}
			})
		}
	}()
}

// stripCell は、一覧の k 番目の枠（映像の縦横比。並び全体を一覧の中央に寄せる）。
// 再生中は、再生の時刻に合わせて左へずらす（滑らかに流れる）。
func (a *App) stripCell(k int) RECT {
	r := a.rcStrip
	gap := a.S(6)
	n := 2*a.stripSide() + 1
	cw := int(float64(r.Bottom-r.Top) * a.videoAspect())
	total := n*cw + (n-1)*gap
	x := int(r.Left) + (int(r.Right-r.Left)-total)/2 + k*(cw+gap)
	if a.play != nil {
		x -= int(a.playSlide().Frac(a.playT) * float64(cw+gap))
	} else {
		x += int((a.stripShift + a.scrollPartial) * float64(cw+gap)) // 位置を動かしたとき・スワイプ中
	}
	return RECT{int32(x), r.Top, int32(x + cw), r.Bottom}
}

func (a *App) drawStrip(dc uintptr) {
	if !a.showThumbs || a.rcStrip.Bottom <= a.rcStrip.Top {
		return
	}
	if a.s != nil && a.ffmpeg == "" {
		call(pSelectObject, dc, a.font)
		call(pSetTextColor, dc, rgb(90, 90, 90))
		drawText(dc, i18n.T("preview.no_ffmpeg"), a.rcStrip, dtCenter|dtVCenter|dtSingleLine|dtEndEllipsis|dtNoPrefix)
		return
	}
	side := a.stripSide()
	ps := a.stripPositions()
	if a.play != nil { // 再生中は、右から入ってくる 1 枚を足す
		ps = append(ps, a.playSlide().After)
	}
	// 流している間に、一覧の外にはみ出した分は描かない
	call(pSaveDC, dc)
	defer call(pRestoreDC, dc, ^uintptr(0)) // -1: 直前に保存した状態
	r := a.rcStrip
	call(pIntersectClipRect, dc, uintptr(r.Left), uintptr(r.Top), uintptr(r.Right), uintptr(r.Bottom))
	for k, p := range ps {
		c := a.stripCell(k)
		if p < 0 {
			fillRect(dc, int(c.Left), int(c.Top), int(c.Right), int(c.Bottom), rgb(60, 60, 60)) // 空の枠
			continue
		}
		fillRect(dc, int(c.Left), int(c.Top), int(c.Right), int(c.Bottom), rgb(17, 17, 17))
		if img := a.stripImgs[stripKey{a.smartOn(), p}]; img != nil {
			drawImage(dc, img, c) // 枠は映像と同じ縦横比なので、余白なく収まる
		}
		if k == side { // 現在位置は枠で強調する（絵の上に重ねる）
			b := int32(a.S(3))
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

// onWheel は、サムネイル一覧・タイムラインの上でのホイール（縦）と、横のスクロール（ホイールの傾け・
// タッチパッドの横スワイプ）で、← / → と同じだけ動く。量をためて、1 目盛り（120）ごとに 1 つ動く
// （タッチパッドは少しずつ届くため）。後ろへ進むのは、ホイールを下へ回したとき・右へスクロールしたとき。
// タッチパッドでは横の動きだけを使う（斜めに動かしたときに縦と横が混ざらないように）。縦の量が 1 目盛りに
// 満たないもの（タッチパッドの縦の動き）と、横の動きの直後の縦の動きは使わない。
// 仕様: docs/spec/gui.md#位置の移動すべてキーフレーム単位
func (a *App) onWheel(horiz bool, delta int, lp uintptr) {
	if horiz {
		a.lastHWheel = time.Now()
	} else if delta%120 != 0 || time.Since(a.lastHWheel) < 300*time.Millisecond {
		return
	}
	pt := POINT{int32(int16(lp & 0xFFFF)), int32(int16((lp >> 16) & 0xFFFF))} // 画面の座標
	call(pScreenToClient, a.hwnd, uintptr(unsafe.Pointer(&pt)))
	in := func(r RECT) bool { return pt.X >= r.Left && pt.X < r.Right && pt.Y >= r.Top && pt.Y < r.Bottom }
	if !a.need() || !(in(a.rcTL) || (a.showThumbs && in(a.rcStrip))) {
		a.wheelAcc = 0
		return
	}
	if !horiz {
		delta = -delta // 縦のホイールは、手前（下）へ回すと負
	}
	a.wheelAcc += delta
	n := a.wheelAcc / 120
	a.wheelAcc -= n * 120
	if n != 0 {
		a.swipeStepping = horiz // タッチパッドのスワイプは、指の動きに合わせてもう動かしている
		a.step(n)
		a.swipeStepping = false
	}
	// タッチパッドの横スワイプでは、一覧を指の動きに合わせて動かす（1 目盛りに満たない分）
	if horiz {
		a.scrollPartial = -float64(a.wheelAcc) / 120
		a.lastWheel = time.Now()
		a.startStripAnim()
	}
}

// 位置を動かしたときに、サムネイル一覧を滑らかに流す（Mac 版と同じ）。仕様: docs/spec/preview.md#サムネイル一覧
const stripAnimTimer = 3

// stripMoved は、位置を動かす前の一覧 old と、動かしたあとの一覧から、新しい中央の絵が元いた所から中央へ
// 滑らかに動くように、ずらす量を足す。
func (a *App) stripMoved(old []int) {
	if !a.showThumbs || a.play != nil || a.swipeStepping {
		return
	}
	cur := a.stripPositions()
	if len(cur) != len(old) {
		return
	}
	mid := len(cur) / 2
	for i, p := range old {
		if p == cur[mid] && p >= 0 && i != mid {
			a.stripShift += float64(i - mid)
			a.stripAnimFrom, a.stripAnimAt = a.stripShift, time.Now()
			a.startStripAnim()
			return
		}
	}
}

func (a *App) startStripAnim() { call(pSetTimer, a.hwnd, stripAnimTimer, 15, 0) }

// onStripAnim は、ずらす量を 0.2 秒で 0 へ戻す（だんだん遅く）。スワイプの途中の分は、0.15 秒動きが無ければ戻す。
func (a *App) onStripAnim() {
	if a.stripShift != 0 {
		p := min(time.Since(a.stripAnimAt).Seconds()/0.2, 1)
		a.stripShift = a.stripAnimFrom * (1 - p) * (1 - p)
		if p >= 1 {
			a.stripShift = 0
		}
	}
	if a.scrollPartial != 0 && time.Since(a.lastWheel) > 150*time.Millisecond {
		a.scrollPartial *= 0.6
		if math.Abs(a.scrollPartial) < 0.01 {
			a.scrollPartial, a.wheelAcc = 0, 0
		}
	}
	if a.stripShift == 0 && a.scrollPartial == 0 {
		call(pKillTimer, a.hwnd, stripAnimTimer)
	}
	call(pInvalidateRect, a.hwnd, uintptr(unsafe.Pointer(&a.rcStrip)), 0)
}
