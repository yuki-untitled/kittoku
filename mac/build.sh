#!/bin/bash
# Mac 版をビルドする: Go の core を c-archive（ユニバーサル）にし、Swift の画面とつないで kittoku.app を作る。
# 使い方: mac/build.sh [debug|release]   出力: mac/build/kittoku.app
# 仕様: docs/spec/release.md#mac-版
set -euo pipefail
cd "$(dirname "$0")"
conf="${1:-release}"
out=build
mkdir -p "$out"
export MACOSX_DEPLOYMENT_TARGET=14.0

# Go の core（両方の CPU 向けに作ってから 1 つにまとめる）
for arch in arm64 amd64; do
  carch=$arch; [ "$arch" = amd64 ] && carch=x86_64
  CGO_ENABLED=1 GOOS=darwin GOARCH=$arch CC="clang -arch $carch" CGO_CFLAGS="-mmacosx-version-min=14.0" \
    go build -trimpath -buildmode=c-archive -o "$out/go-$arch/libkittoku.a" ./bridge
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
ver=$(sed -n 's/^var Version = "\(.*\)"/\1/p' ../core/project.go)
plutil -replace CFBundleShortVersionString -string "${ver%%-*}" "$app/Contents/Info.plist"
plutil -replace CFBundleVersion -string "$ver" "$app/Contents/Info.plist"
# 同梱する ffmpeg（あれば）。配布用のパッケージでは必ず入れる
if [ -n "${KITTOKU_FFMPEG:-}" ]; then
  cp "$KITTOKU_FFMPEG" "$app/Contents/MacOS/ffmpeg"
fi
codesign --force --sign - --deep "$app" >/dev/null 2>&1 || true # 署名なし（アドホック）。仕様: docs/spec/release.md
echo "$app"
