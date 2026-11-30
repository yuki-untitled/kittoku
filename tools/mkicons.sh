#!/bin/bash
# アプリアイコンを作る: assets/icon/icon.swift で描き、Mac 用の .icns と Windows 用の .ico にする（macOS で動かす）。
# 出力（リポジトリに入れる）: assets/icon/kittoku.icns・kittoku.ico・kittoku-mac.png・kittoku-windows.png
# .ico を作り直したら、tools/mksyso.py で Windows のリソース（.syso）も作り直す。
# 仕様: docs/spec/release.md#アプリアイコン
set -euo pipefail
cd "$(dirname "$0")/../assets/icon"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

swift icon.swift mac kittoku-mac.png
swift icon.swift windows kittoku-windows.png

# Mac: 16〜512 の 1 倍と 2 倍
set="$work/kittoku.iconset"
mkdir -p "$set"
for s in 16 32 128 256 512; do
  sips -z $s $s kittoku-mac.png --out "$set/icon_${s}x${s}.png" >/dev/null
  sips -z $((s * 2)) $((s * 2)) kittoku-mac.png --out "$set/icon_${s}x${s}@2x.png" >/dev/null
done
iconutil -c icns "$set" -o kittoku.icns

# Windows: 16〜256（拡大率 100〜200% のタスクバー・エクスプローラーで使う大きさ）を PNG のまま 1 つの .ico に入れる
sizes=(16 20 24 32 40 48 64 256)
for s in "${sizes[@]}"; do
  sips -z $s $s kittoku-windows.png --out "$work/w$s.png" >/dev/null
done
python3 - "$work" "${sizes[@]}" <<'PY'
import struct, sys
work, sizes = sys.argv[1], [int(s) for s in sys.argv[2:]]
imgs = [open(f"{work}/w{s}.png", "rb").read() for s in sizes]
out = struct.pack("<HHH", 0, 1, len(imgs))
off = 6 + 16 * len(imgs)
for s, d in zip(sizes, imgs):
    out += struct.pack("<BBBBHHII", s % 256, s % 256, 0, 0, 1, 32, len(d), off)
    off += len(d)
open("kittoku.ico", "wb").write(out + b"".join(imgs))
PY
ls -la kittoku.icns kittoku.ico kittoku-mac.png kittoku-windows.png
