package editor

// MP4 への入れ替え・変換で、Windows 版と Mac 版が共通に使うもの。
// 仕様: docs/spec/convert.md

import (
	"time"

	"github.com/yuki-untitled/kittoku/i18n"
)

// ConvCodecs と ConvQualities は、かんたん設定で選べるコーデックと画質（画面に並べる順）。
var (
	ConvCodecs    = []string{"h264", "hevc", "av1"}
	ConvQualities = []string{"high", "standard", "small"}
)

// IsMP4 は、出力形式が MP4（入れ替えか変換）か。
func IsMP4(format string) bool { return format == "mp4" || format == "mp4-remux" }

// FmtDuration は、「3 分」「40 秒」のような、おおよその長さ（目安や残り時間に使う）。
func FmtDuration(d time.Duration) string {
	if d >= time.Minute {
		return i18n.T("dur.min", int(d.Minutes()+0.5))
	}
	return i18n.T("dur.sec", max(1, int(d.Seconds()+0.5)))
}
