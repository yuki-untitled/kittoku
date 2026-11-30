#!/bin/bash
# AVCHD とほぼ同じ形式のテスト用の動画を ffmpeg で合成する（本物の AVCHD の録画が手元に無いとき用）。
#   映像: H.264 High・1920×1080・1080i（トップフィールドファースト。59.94 コマの絵を 2 枚ずつ組み合わせた本物のインターレース）
#         約 17Mbps、キーフレームは 0.5 秒ごと（B フレーム 2 枚）
#   音声: AC-3 ステレオ 256kbps
#   入れ物: 192 バイトのパケット（.MTS）。PID は AVCHD と同じ（映像 0x1011、音声 0x1100）
# 本物のビデオカメラとは、インターレースの記録方式（x264 はフレームの中で混ぜる方式だけ）や GOP の作り方が違うことがある。
# 本物の録画での確認は別に行う（docs/spec/sample-tests.md）。
# 使い方: tools/mkavchd.sh [出力先フォルダ（既定 samples/synthetic）] [秒（既定 60）]
# 仕様: docs/spec/sample-tests.md#最初に用意するサンプル
set -euo pipefail
cd "$(dirname "$0")/.."
out="${1:-samples/synthetic}"
sec="${2:-60}"
mkdir -p "$out"
mts="$out/avchd-synth-1080i.mts"
ffmpeg -hide_banner -loglevel error -y \
  -f lavfi -i "testsrc2=size=1920x1080:rate=60000/1001" \
  -f lavfi -i "sine=f=440:sample_rate=48000" -f lavfi -i "sine=f=660:sample_rate=48000" \
  -filter_complex "[0:v]tinterlace=mode=interleave_top,setfield=tff,setsar=1[v];[1:a][2:a]amerge=inputs=2[a]" \
  -map "[v]" -map "[a]" -t "$sec" \
  -c:v libx264 -preset faster -profile:v high -level 4.0 -pix_fmt yuv420p \
  -flags +ilme+ildct -x264-params "interlaced=1:tff=1:keyint=15:min-keyint=15:bframes=2:scenecut=0:nal-hrd=vbr" \
  -b:v 17M -maxrate 24M -bufsize 12M \
  -c:a ac3 -b:a 256k -ac 2 \
  -streamid 0:0x1011 -streamid 1:0x1100 -mpegts_pmt_start_pid 0x100 \
  -mpegts_m2ts_mode 1 -f mpegts "$mts"
cat > "${mts%.mts}.json" <<JSON
{
  "種類": "AVCHD（合成）",
  "映像": "H.264 1920x1080 1080i 16:9",
  "パケット": "192バイト",
  "機器": "ffmpeg で合成（tools/mkavchd.sh）。本物のビデオカメラの録画ではない",
  "確かめたいこと": ["H.264 1080i のスマートカット（本物の AVCHD での確認は別に行う）"]
}
JSON
echo "$mts"
