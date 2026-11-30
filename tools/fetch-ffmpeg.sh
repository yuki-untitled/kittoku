#!/bin/bash
# 配布パッケージに同梱する ffmpeg を取得し、SHA-256 を照合して取り出す。
# 使い方: tools/fetch-ffmpeg.sh <windows-amd64|windows-arm64|macos-universal|linux-amd64|source> <出力先フォルダ>
#   linux-amd64 は配布には使わない。CI のテストで、配るものと同じ版の ffmpeg と ffprobe を使うため。
#   macos-universal は、Apple Silicon 用と Intel 用を取得して 1 つのユニバーサル版にまとめる（lipo が要る）。
#   source は、同梱した版の FFmpeg のソース（ffmpeg-<版>.tar.xz）を取得する（Releases に一緒に置くため）。
# 取得先と SHA-256 は tools/ffmpeg.json に固定してある。照合できなければ止める。
# 仕様: docs/spec/release.md#ffmpeg-の同梱
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
target="$1"
out="$2"
mkdir -p "$out"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

field() { # field <鍵> <項目>: tools/ffmpeg.json から値を読む
  python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))[sys.argv[2]][sys.argv[3]])' "$here/ffmpeg.json" "$1" "$2"
}

sha256() { if command -v sha256sum >/dev/null; then sha256sum "$1" | cut -d' ' -f1; else shasum -a 256 "$1" | cut -d' ' -f1; fi; }

# fetch <鍵> <取り出し先> [ほかに取り出すもの <取り出し先>]: 取得して照合し、zip・tar.xz の中の ffmpeg を取り出す
fetch() {
  local key="$1" dest="$2" url sum member zip got path
  url="$(field "$key" url)"
  sum="$(field "$key" sha256)"
  member="$(field "$key" member)"
  zip="$work/$key.archive"
  curl -fsSL --retry 3 -o "$zip" "$url"
  got="$(sha256 "$zip")"
  if [ "$got" != "$sum" ]; then
    echo "SHA-256 が一致しません: $key" >&2
    echo "  期待: $sum" >&2
    echo "  実際: $got" >&2
    exit 1
  fi
  mkdir -p "$work/$key"
  case "$url" in
    *.tar.xz) tar -xJf "$zip" -C "$work/$key" ;;
    *) unzip -q "$zip" -d "$work/$key" ;;
  esac
  shift 2
  set -- "$member" "$dest" "$@"
  while [ $# -ge 2 ]; do
    # 中の最上位のフォルダ名はビルドごとに変わるので、末尾の並び（bin/ffmpeg.exe など）で探す
    path="$(cd "$work/$key" && find . -type f \( -path "*/$1" -o -path "./$1" \) | head -1)"
    [ -n "$path" ] || { echo "$key の中に $1 がありません" >&2; exit 1; }
    cp "$work/$key/$path" "$2"
    chmod +x "$2"
    shift 2
  done
}

case "$target" in
  windows-amd64 | windows-arm64)
    fetch "$target" "$out/ffmpeg.exe"
    ;;
  linux-amd64)
    fetch linux-amd64 "$out/ffmpeg" bin/ffprobe "$out/ffprobe"
    ;;
  source)
    url="$(field source url)"
    file="$out/$(basename "$url")"
    curl -fsSL --retry 3 -o "$file" "$url"
    got="$(sha256 "$file")"
    if [ "$got" != "$(field source sha256)" ]; then
      echo "SHA-256 が一致しません: source（実際: $got）" >&2
      rm -f "$file"
      exit 1
    fi
    ;;
  macos-universal)
    fetch macos-arm64 "$work/ffmpeg-arm64"
    fetch macos-amd64 "$work/ffmpeg-amd64"
    lipo -create "$work/ffmpeg-arm64" "$work/ffmpeg-amd64" -output "$out/ffmpeg"
    ;;
  *)
    echo "対象が違います: ${target}（windows-amd64 / windows-arm64 / macos-universal / linux-amd64 / source）" >&2
    exit 2
    ;;
esac
echo "$out"
