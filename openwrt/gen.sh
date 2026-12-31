#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
export CGO_ENABLED=0 GOOS=linux GOARM=7 GOMIPS=softfloat
mkdir -p openwrt/files dist/openwrt
for a in amd64 arm64 armv7 mipsle; do
 arch=$a
 [ "$a" != armv7 ] || arch=arm
 GOARCH=$arch go build -tags lite -trimpath -buildvcs=false -ldflags='-s -w' -o "openwrt/files/cups-console-$a" ./cmd/server
done
python3 openwrt/package.py
