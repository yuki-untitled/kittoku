package main

// 現在位置のプレビューを ffmpeg で取り出す・外部プレーヤーで開く。仕様: docs/spec/preview.md

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"unsafe"
)

// ------------------------------------------------------------------
// サムネイル(ffmpegがあれば)
// ------------------------------------------------------------------
func findExe(names []string, extra []string) string {
	exe, _ := os.Executable()
	dirs := append([]string{filepath.Dir(exe)}, extra...)
	for _, n := range names {
		for _, d := range dirs {
			p := filepath.Join(d, n+".exe")
			if st, err := os.Stat(p); err == nil && !st.IsDir() {
				return p
			}
		}
		if p, err := exec.LookPath(n); err == nil {
			return p
		}
	}
	return ""
}

func hiddenCmd(ctx context.Context, name string, args ...string) *exec.Cmd {
	var c *exec.Cmd
	if ctx != nil {
		c = exec.CommandContext(ctx, name, args...)
	} else {
		c = exec.Command(name, args...)
	}
	c.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x08000000} // CREATE_NO_WINDOW
	return c
}

func decodePPM(d []byte) *thumbImg {
	if len(d) < 11 || d[0] != 'P' || d[1] != '6' {
		return nil
	}
	pos := 2
	readInt := func() int {
		for pos < len(d) && (d[pos] == ' ' || d[pos] == '\n' || d[pos] == '\r' || d[pos] == '\t') {
			pos++
		}
		v := 0
		for pos < len(d) && d[pos] >= '0' && d[pos] <= '9' {
			v = v*10 + int(d[pos]-'0')
			pos++
		}
		return v
	}
	w, h, mx := readInt(), readInt(), readInt()
	pos++ // 1文字の空白
	if w <= 0 || h <= 0 || mx != 255 || pos+w*h*3 > len(d) {
		return nil
	}
	stride := (w*3 + 3) &^ 3
	out := make([]byte, stride*h)
	for y := 0; y < h; y++ {
		src := d[pos+y*w*3 : pos+(y+1)*w*3]
		dst := out[y*stride:]
		for x := 0; x < w; x++ {
			dst[x*3], dst[x*3+1], dst[x*3+2] = src[x*3+2], src[x*3+1], src[x*3]
		}
	}
	return &thumbImg{w, h, out}
}

func (a *App) startThumb() {
	if a.ffmpeg == "" || !a.need() {
		return
	}
	a.thumbSeq++
	seq := a.thumbSeq
	args := a.frameArgs(a.s.Cur)
	ph := int(a.rcPreview.Bottom - a.rcPreview.Top)
	wd := min(max(ph*16/9, 320), 1280)
	path, ff := a.s.Info.Path, a.ffmpeg
	go func() {
		// 仕様: docs/spec/bugs/000_preview-aspect-ratio.md
		img := grab(ff, path, args(path, wd))
		a.post(func() {
			if seq != a.thumbSeq || a.play != nil { // 再生中は、再生の絵を上書きしない
				return
			}
			if img != nil {
				a.thumb = img
				a.invalidate()
			}
			a.startStrip() // 一覧は、プレビューのあとに取得する
		})
	}()
}

func (a *App) openPlayer() {
	if !a.need() {
		return
	}
	t := fmt.Sprintf("%.3f", a.posT(a.s.Cur))
	p := a.s.Info.Path
	pf := os.Getenv("ProgramFiles")
	if pl := findExe([]string{"ffplay"}, nil); pl != "" {
		hiddenCmd(nil, pl, "-ss", t, p).Start()
	} else if pl := findExe([]string{"mpv"}, nil); pl != "" {
		hiddenCmd(nil, pl, "--start="+t, p).Start()
	} else if pl := findExe([]string{"vlc"}, []string{filepath.Join(pf, "VideoLAN", "VLC")}); pl != "" {
		hiddenCmd(nil, pl, "--start-time="+t, p).Start()
	} else {
		call(pShellExecuteW, 0, uintptr(unsafe.Pointer(w16("open"))), uintptr(unsafe.Pointer(w16(p))), 0, 0, swShowNormal)
	}
}
