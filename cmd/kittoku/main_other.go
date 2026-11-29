//go:build !windows

package main

import (
	"fmt"
	"github.com/yuki-untitled/kittoku/core"
	"os"
	"strconv"
)

// Windows以外ではコアの動作確認用CLIのみ（正式な CLI は docs/spec/cli.md で定める予定）。
// 仕様: docs/spec/cut-export.md
func main() {
	a := os.Args
	if len(a) >= 3 && a[1] == "--info" {
		info, err := core.Scan(a[2], nil, nil)
		if err != nil {
			fmt.Println("ERR", err)
			os.Exit(1)
		}
		fmt.Printf("psize=%d total=%d codec=%s pid=0x%X dur=%.3f kf=%d\n", info.PSize, info.Total, info.CodecName(), info.VideoPID, info.Duration, len(info.Keyframes))
		for _, k := range info.Keyframes {
			fmt.Printf("KF %d %.4f\n", k.Pkt, k.T)
		}
		return
	}
	if (len(a) == 6 || len(a) == 7) && a[1] == "--cut" {
		info, err := core.Scan(a[2], nil, nil)
		if err != nil {
			fmt.Println("ERR", err)
			os.Exit(1)
		}
		t0, _ := strconv.ParseFloat(a[4], 64)
		t1, _ := strconv.ParseFloat(a[5], 64)
		s, e := core.SnapRange(info, t0, t1)
		of := 0
		if len(a) == 7 {
			of, _ = strconv.Atoi(a[6])
		}
		n, err := core.Export(info, [][2]int64{{s, e}}, a[3], of, nil, nil)
		if err != nil {
			fmt.Println("ERR", err)
			os.Exit(1)
		}
		fmt.Printf("wrote %d bytes (packets %d..%d)\n", n, s, e)
		return
	}
	fmt.Println("このOSではGUI未対応です。usage: kittoku --info FILE | --cut IN OUT START END [188|192]")
}
