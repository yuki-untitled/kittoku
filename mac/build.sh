#!/bin/bash
# Mac 版をビルドする: Go の core を c-archive（ユニバーサル）にし、Swift の画面とつないで kittoku.app を作る。
# 使い方: mac/build.sh [debug|release]   出力: mac/build/kittoku.app
# 環境変数: KITTOKU_VERSION（入れるバージョン。無ければ core/core.go のもの）、
#           KITTOKU_FFMPEG（同梱する ffmpeg。配布用のパッケージでは必ず指定する。tools/package.sh が使う）
# 仕様: docs/spec/release.md#mac-版
set -euo pipefail
cd "$(dirname "$0")"
conf="${1:-release}"
out=build
mkdir -p "$out"
export MACOSX_DEPLOYMENT_TARGET=14.0
ver="${KITTOKU_VERSION:-$(sed -n 's/^var Version = "\(.*\)"/\1/p' ../core/core.go)}"

# Go の core（両方の CPU 向けに作ってから 1 つにまとめる）
for arch in arm64 amd64; do
  carch=$arch; [ "$arch" = amd64 ] && carch=x86_64
  CGO_ENABLED=1 GOOS=darwin GOARCH=$arch CC="clang -arch $carch" CGO_CFLAGS="-mmacosx-version-min=14.0" \
    go build -trimpath -ldflags "-X github.com/yuki-untitled/kittoku/core.Version=$ver" -buildmode=c-archive -o "$out/go-$arch/libkittoku.a" ./bridge
done
lipo -create "$out/go-arm64/libkittoku.a" "$out/go-amd64/libkittoku.a" -output "$out/libkittoku.a"
cp "$out/go-arm64/libkittoku.h" Sources/CKittoku/libkittoku.h

# Swift の画面
swift build -c "$conf" --arch arm64 --arch x86_64
bin="$(swift build -c "$conf" --arch arm64 --arch x86_64 --show-bin-path)/Kittoku"

# kittoku.app にまとめる
app="$out/kittoku.app"
rm -rf "$app"
mkdir -p "$app/Contents/MacOS" "$app/Contents/Resources"
cp "$bin" "$app/Contents/MacOS/kittoku"
cp Info.plist "$app/Contents/Info.plist"
cp ../assets/icon/kittoku.icns "$app/Contents/Resources/" # アプリアイコン。仕様: docs/spec/release.md#アプリアイコン
plutil -replace CFBundleShortVersionString -string "${ver%%-*}" "$app/Contents/Info.plist"
plutil -replace CFBundleVersion -string "$ver" "$app/Contents/Info.plist"
# コマンドライン版（kittoku-cli）も、アプリの中に入れる（ユニバーサル版。中の ffmpeg を使う）。仕様: docs/spec/release.md#mac-版
for arch in arm64 amd64; do
  GOOS=darwin GOARCH=$arch go build -trimpath -ldflags "-s -w -X github.com/yuki-untitled/kittoku/core.Version=$ver" -o "$out/cli-$arch" ../cmd/kittoku-cli
done
lipo -create "$out/cli-arm64" "$out/cli-amd64" -output "$app/Contents/MacOS/kittoku-cli"
codesign --force --sign - "$app/Contents/MacOS/kittoku-cli" >/dev/null 2>&1 || true
# 同梱する ffmpeg（あれば）。配布用のパッケージでは必ず入れる。ビルドした人の署名はそのまま残す
if [ -n "${KITTOKU_FFMPEG:-}" ]; then
  cp "$KITTOKU_FFMPEG" "$app/Contents/MacOS/ffmpeg"
  cp ../THIRD_PARTY_LICENSES ../LICENSE ../README.md ../README.en.md "$app/Contents/Resources/"
fi
# アプリ全体は、署名なし（アドホック）で封じる。中の ffmpeg の署名は変えない。仕様: docs/spec/release.md
codesign --force --sign - "$app" >/dev/null 2>&1 || true
echo "$app"
