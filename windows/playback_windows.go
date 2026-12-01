package main

// 画面の中での再生（Windows 版）。ffmpeg で映像（RGB の生の画素）と音声（48kHz ステレオ）を取り出し、
// 音声は waveOut で鳴らし、映像は音声の進み（再生した標本の数）に合わせて表示する（音声が時計になるので、ずれない）。
// 仕様: docs/spec/playback.md

import (
	"encoding/binary"
	"errors"
	"github.com/yuki-untitled/kittoku/i18n"
	"io"
	"math"
	"os/exec"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/yuki-untitled/kittoku/internal/editor"
)

var (
	winmm              = syscall.NewLazyDLL("winmm.dll")
	pWaveOutOpen       = winmm.NewProc("waveOutOpen")
	pWaveOutClose      = winmm.NewProc("waveOutClose")
	pWaveOutPrepare    = winmm.NewProc("waveOutPrepareHeader")
	pWaveOutUnprepare  = winmm.NewProc("waveOutUnprepareHeader")
	pWaveOutWrite      = winmm.NewProc("waveOutWrite")
	pWaveOutReset      = winmm.NewProc("waveOutReset")
	pWaveOutGetPostion = winmm.NewProc("waveOutGetPosition")
)

const (
	waveMapper  = ^uintptr(0)
	whdrDone    = 0x1
	timeSamples = 0x2
	playTimerID = 2
	audioBufs   = 10   // 先に渡しておく音声（0.1 秒 × 10）
	audioChunk  = 4800 // 0.1 秒分の標本
)

type waveFormatEx struct {
	FormatTag      uint16
	Channels       uint16
	SamplesPerSec  uint32
	AvgBytesPerSec uint32
	BlockAlign     uint16
	BitsPerSample  uint16
	Size           uint16
}

type waveHdr struct {
	Data          uintptr
	BufferLength  uint32
	BytesRecorded uint32
	User          uintptr
	Flags         uint32
	Loops         uint32
	Next          uintptr
	Reserved      uintptr
}

type mmTime struct {
	Type uint32
	Val  uint32
	_    [4]byte
}

type playFrame struct {
	t   float64
	img *thumbImg
}

type player struct {
	start                     float64
	wall                      time.Time
	video                     *exec.Cmd
	audio                     *exec.Cmd
	hwo                       uintptr
	mu                        sync.Mutex
	frames                    []playFrame
	slots                     chan struct{} // 先に読んでおくフレームの数
	ended                     bool          // 映像を出し切った
	audioOn, noAudio, stopped bool
	bufs                      [audioBufs][]byte
	hdrs                      [audioBufs]waveHdr
	done                      chan struct{}
}

// startPlay は、現在位置の時刻から映像と音声を再生する。
func (a *App) startPlay() {
	if a.play != nil || !a.need() || a.ffmpeg == "" || a.busy || a.s.Cur >= a.posCount()-1 {
		return
	}
	t := a.posT(a.s.Cur)
	h := 540
	w := int(float64(h)*a.videoAspect()) / 2 * 2
	p := &player{start: t, wall: time.Now(), slots: make(chan struct{}, 8), done: make(chan struct{})}
	p.video = hiddenCmd(nil, a.ffmpeg, editor.PlayVideoArgs(a.s.Info.Path, t, w, h)...)
	p.audio = hiddenCmd(nil, a.ffmpeg, editor.PlayAudioArgs(a.s.Info.Path, t)...)
	vout, err1 := p.video.StdoutPipe()
	aout, err2 := p.audio.StdoutPipe()
	err := errors.Join(err1, err2)
	if err == nil {
		err = p.video.Start()
	}
	if err != nil { // 再生を始められない理由を、状態の欄に出す（黙って何もしないと、原因が分からないため）
		setText(a.lblStatus, i18n.T("msg.play_failed", err))
		return
	}
	if p.audio.Start() != nil {
		p.noAudio = true
	} else if !p.openWave() {
		p.audio.Process.Kill()
		p.noAudio = true
	}
	a.play = p
	a.playT = t
	a.playStripC = a.s.Cur
	go p.readVideo(vout, w, h)
	if !p.noAudio {
		go p.readAudio(aout)
	}
	call(pSetTimer, a.hwnd, playTimerID, 15, 0)
	a.updatePlayButton()
}

func (p *player) openWave() bool {
	f := waveFormatEx{FormatTag: 1, Channels: 2, SamplesPerSec: editor.PlayAudioRate, BitsPerSample: 16, BlockAlign: 4,
		AvgBytesPerSec: editor.PlayAudioRate * 4}
	r := call(pWaveOutOpen, uintptr(unsafe.Pointer(&p.hwo)), waveMapper, uintptr(unsafe.Pointer(&f)), 0, 0, 0)
	return r == 0
}

// now は、いま再生している時刻（秒）。音声があれば鳴らした標本の数、無ければ経過時間で決める。
// 音声が届くまで（最初の 1 秒）は、始めの時刻のまま待つ。
func (p *player) now() float64 {
	p.mu.Lock()
	on, no := p.audioOn, p.noAudio
	p.mu.Unlock()
	if on {
		mt := mmTime{Type: timeSamples}
		if call(pWaveOutGetPostion, p.hwo, uintptr(unsafe.Pointer(&mt)), unsafe.Sizeof(mt)) == 0 && mt.Type == timeSamples {
			return p.start + float64(mt.Val)/editor.PlayAudioRate
		}
	}
	waited := time.Since(p.wall).Seconds()
	if no || waited > 1 {
		return p.start + waited
	}
	return p.start
}

func (p *player) isStopped() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.stopped
}

func (p *player) readVideo(r io.Reader, w, h int) {
	size := w * h * 3
	stride := (w*3 + 3) &^ 3
	for k := 0; ; k++ {
		buf := make([]byte, size)
		if _, err := io.ReadFull(r, buf); err != nil || p.isStopped() {
			break
		}
		img := &thumbImg{w, h, make([]byte, stride*h)}
		for y := 0; y < h; y++ {
			src, dst := buf[y*w*3:(y+1)*w*3], img.bgr[y*stride:]
			for x := 0; x < w; x++ {
				dst[x*3], dst[x*3+1], dst[x*3+2] = src[x*3+2], src[x*3+1], src[x*3]
			}
		}
		select {
		case p.slots <- struct{}{}:
		case <-p.done:
			return
		}
		p.mu.Lock()
		p.frames = append(p.frames, playFrame{p.start + float64(k)/editor.PlayFPS, img})
		p.mu.Unlock()
	}
	p.mu.Lock()
	p.ended = true
	p.mu.Unlock()
}

// readAudio は、32 ビット浮動小数の音声を 16 ビットに直し、waveOut の 10 個の入れ物に順に渡す。
func (p *player) readAudio(r io.Reader) {
	in := make([]byte, audioChunk*8)
	for i := range p.bufs {
		p.bufs[i] = make([]byte, audioChunk*4)
	}
	for n := 0; ; n++ {
		k, err := io.ReadFull(r, in)
		k -= k % 8
		if k == 0 || p.isStopped() {
			break
		}
		i := n % audioBufs
		h := &p.hdrs[i]
		if n >= audioBufs { // 前に渡した分が鳴り終わるのを待つ
			for h.Flags&whdrDone == 0 {
				if p.isStopped() {
					return
				}
				time.Sleep(5 * time.Millisecond)
			}
			call(pWaveOutUnprepare, p.hwo, uintptr(unsafe.Pointer(h)), unsafe.Sizeof(*h))
		}
		out := p.bufs[i]
		for s := 0; s < k/4; s++ {
			f := math.Float32frombits(binary.LittleEndian.Uint32(in[s*4:]))
			v := int16(max(-32768, min(32767, float64(f)*32767)))
			binary.LittleEndian.PutUint16(out[s*2:], uint16(v))
		}
		*h = waveHdr{Data: uintptr(unsafe.Pointer(&out[0])), BufferLength: uint32(k / 2)}
		call(pWaveOutPrepare, p.hwo, uintptr(unsafe.Pointer(h)), unsafe.Sizeof(*h))
		call(pWaveOutWrite, p.hwo, uintptr(unsafe.Pointer(h)), unsafe.Sizeof(*h))
		p.mu.Lock()
		p.audioOn = true
		p.mu.Unlock()
		if err != nil {
			break
		}
	}
	p.mu.Lock()
	if !p.audioOn {
		p.noAudio = true
	}
	p.mu.Unlock()
}

// frameAt は、時刻 t までに表示するべき最後のフレーム（無ければ nil）と、映像を出し切ったかを返す。
func (p *player) frameAt(t float64) (*thumbImg, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	var img *thumbImg
	for len(p.frames) > 0 && p.frames[0].t <= t {
		img = p.frames[0].img
		p.frames = p.frames[1:]
		<-p.slots
	}
	return img, p.ended && len(p.frames) == 0
}

func (p *player) stop() {
	p.mu.Lock()
	p.stopped = true
	p.mu.Unlock()
	close(p.done)
	for _, c := range []*exec.Cmd{p.video, p.audio} {
		if c.Process != nil {
			c.Process.Kill()
		}
	}
	if p.hwo != 0 {
		call(pWaveOutReset, p.hwo)
		for i := range p.hdrs {
			call(pWaveOutUnprepare, p.hwo, uintptr(unsafe.Pointer(&p.hdrs[i])), unsafe.Sizeof(p.hdrs[i]))
		}
		call(pWaveOutClose, p.hwo)
	}
}

// onPlayTimer は、再生中に 15ms ごとに呼ばれ、時刻に合ったフレームを表示する。
func (a *App) onPlayTimer() {
	p := a.play
	if p == nil {
		call(pKillTimer, a.hwnd, playTimerID)
		return
	}
	t := p.now()
	img, ended := p.frameAt(t)
	if img != nil {
		a.thumb = img
	}
	a.playT = t
	if a.captionIndex() != a.capShown { // 字幕が変わったら、字幕の欄も合わせる。仕様: docs/spec/captions.md#字幕の一覧から移動
		a.syncCaptionSel()
	}
	if c := a.stripCenter(); c != a.playStripC { // キーフレームを越えたら、一覧を進めて取得する
		a.playStripC = c
		a.startStrip()
	}
	a.invalidate()
	if ended {
		a.stopPlay(true)
	}
}

// stopPlay は、再生を止め、止めた時刻に最も近い位置を現在位置にする（終わりまで再生したら末尾）。
// 位置を動かす操作の前にも呼ぶ（再生中の操作は、止めた位置を基準にする）。
// 仕様: docs/spec/playback.md#再生と停止
func (a *App) stopPlay(atEnd bool) {
	p := a.play
	if p == nil {
		return
	}
	t := p.now()
	p.stop()
	a.play = nil
	call(pKillTimer, a.hwnd, playTimerID)
	if atEnd {
		a.s.GoTo(a.s.End())
	} else {
		a.s.GoTo(a.s.NearestPos(t))
	}
	a.updatePlayButton()
	a.syncCaptionSel()
	a.invalidate()
	call(pSetTimer, a.hwnd, 1, 50, 0) // 止めた位置の静止画を取り直す
}

func (a *App) togglePlay() {
	if a.play != nil {
		a.stopPlay(false)
	} else {
		a.startPlay()
	}
}

// displayT は、タイムラインの線・位置の表示・字幕に使う時刻（再生中は再生している時刻）。
func (a *App) displayT() float64 {
	if a.play != nil {
		return a.playT
	}
	return a.posT(a.s.Cur)
}

// updatePlayButton は、再生ボタンの絵（再生 / 停止）と、押せるかを合わせる。
func (a *App) updatePlayButton() {
	h := a.btn[idPlay]
	if h == 0 {
		return
	}
	glyph := "" // Play
	if a.play != nil {
		glyph = "" // Pause
	}
	setText(h, glyph)
	en := uintptr(0)
	if a.need() && a.ffmpeg != "" && !a.busy {
		en = 1
	}
	call(pEnableWindow, h, en)
	a.updateTips()
}
