#!/bin/bash
# 配布パッケージを作る。ffmpeg は tools/fetch-ffmpeg.sh で取得・照合して同梱する。
# 使い方: tools/package.sh <バージョン（例 0.1.0）> <windows-amd64|windows-arm64|macos> [出力先（既定 dist）]
#   windows-*: どの OS でも作れる（Go のクロスコンパイル）。出力 kittoku-<版>-windows-{x64,arm64}.zip
#              中身は kittoku.exe（画面・CLI・ffmpeg をすべて内包）と、ライセンス・README だけ
#   macos:     macOS で作る（Xcode が要る）。出力 kittoku-<版>-macos.dmg（ユニバーサル版。中身は kittoku.app だけ。
#              ffmpeg・kittoku-cli・ライセンス・README はアプリの中）
# 仕様: docs/spec/release.md
set -euo pipefail
root="$(cd "$(dirname "$0")/.." && pwd)"
ver="${1#v}"
target="$2"
dist="$(mkdir -p "${3:-$root/dist}" && cd "${3:-$root/dist}" && pwd)"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
cd "$root"
ldver="-X github.com/yuki-untitled/kittoku/core.Version=$ver"

# THIRD_PARTY_LICENSES が、同梱する ffmpeg（tools/ffmpeg.json）と食い違っていないか確かめる
python3 - <<'PY'
import json, re, sys
pins = json.load(open("tools/ffmpeg.json"))
text = open("THIRD_PARTY_LICENSES").read()
need = ["FFmpeg " + pins["version"], pins["source"]["url"].rsplit("/", 1)[1], "GNU GENERAL PUBLIC LICENSE", "Version 3, 29 June 2007", "libaribcaption"]
for k in ("windows-amd64", "windows-arm64"):
    need.append(re.search(r"/download/([^/]+)/", pins[k]["url"]).group(1))  # BtbN のビルドの名前
need.append("release " + pins["version"])  # Mac 版（Martin Riedl のビルド）
miss = [n for n in need if n not in text]
if miss:
    sys.exit("THIRD_PARTY_LICENSES に次が書かれていません（tools/ffmpeg.json と合わせてください）: " + ", ".join(miss))
PY

docs=(LICENSE THIRD_PARTY_LICENSES README.md README.en.md)

case "$target" in
  windows-amd64 | windows-arm64)
    arch="${target#windows-}"
    label=x64
    [ "$arch" = arm64 ] && label=arm64
    name="kittoku-$ver-windows-$label"
    dir="$work/$name"
    mkdir -p "$dir"
    # ffmpeg を圧縮して kittoku.exe に内包する（初めて使うときに %LOCALAPPDATA%\kittoku へ取り出す）。
    # CLI としても使えるよう、コンソールのアプリとして作る（-H windowsgui を付けない）。仕様: docs/spec/release.md#windows-版
    tools/fetch-ffmpeg.sh "$target" "$work/ff" >/dev/null
    gz="$root/windows/ffmpeg.exe.gz"
    trap 'rm -rf "$work" "$gz"' EXIT
    gzip -9 -c "$work/ff/ffmpeg.exe" > "$gz"
    GOOS=windows GOARCH=$arch go build -trimpath -tags embedffmpeg -ldflags "-s -w $ldver" -o "$dir/kittoku.exe" ./windows
    rm -f "$gz"
    cp "${docs[@]}" "$dir/"
    rm -f "$dist/$name.zip"
    (cd "$work" && zip -qr -X "$dist/$name.zip" "$name")
    echo "$dist/$name.zip"
    ;;
  macos)
    name="kittoku-$ver-macos"
    tools/fetch-ffmpeg.sh macos-universal "$work/ffmpeg" >/dev/null
    KITTOKU_VERSION="$ver" KITTOKU_FFMPEG="$work/ffmpeg/ffmpeg" mac/build.sh release >/dev/null
    # kittoku-cli・ライセンス・README は kittoku.app の中に入っている（mac/build.sh）。dmg の中身はアプリだけ
    # 開くと、kittoku.app を Applications フォルダへドラッグする定番の窓になる dmg を作る（dmgbuild。版は固定）
    swift tools/dmg/background.swift "$work"
    tiffutil -cathidpicheck "$work/bg.png" "$work/bg@2x.png" -out "$work/bg.tiff" >/dev/null 2>&1
    python3 -m venv "$work/venv"
    "$work/venv/bin/pip" install -q --disable-pip-version-check -r tools/dmg/requirements.txt
    rm -f "$dist/$name.dmg"
    "$work/venv/bin/dmgbuild" -s tools/dmg/settings.py -D app="$root/mac/build/kittoku.app" \
      -D background="$work/bg.tiff" "kittoku $ver" "$dist/$name.dmg" >/dev/null
    echo "$dist/$name.dmg"
    ;;
  *)
    echo "対象が違います: ${target}（windows-amd64 / windows-arm64 / macos）" >&2
    exit 2
    ;;
esac
