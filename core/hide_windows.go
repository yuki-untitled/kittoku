package core

import (
	"os/exec"
	"syscall"
)

// HideWindow は、ffmpeg を呼ぶときにコンソールの窓を出さない。
func HideWindow(c *exec.Cmd) {
	c.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x08000000} // CREATE_NO_WINDOW
}
