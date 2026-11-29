package core

import (
	"os/exec"
	"syscall"
)

// hideWindow は、ffmpeg を呼ぶときにコンソールの窓を出さない。
func hideWindow(c *exec.Cmd) {
	c.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x08000000} // CREATE_NO_WINDOW
}
