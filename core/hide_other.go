//go:build !windows

package core

import "os/exec"

func HideWindow(*exec.Cmd) {}
