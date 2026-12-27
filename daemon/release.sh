#!/bin/sh
# Builds workyd for every system it runs on.
# Usage: release.sh <version> <directory for the files>
set -eu

version=$1
mkdir -p "$2"
out=$(cd "$2" && pwd)
cd "$(dirname "$0")"

for target in windows/amd64 windows/arm64 linux/amd64 linux/arm64 darwin/amd64 darwin/arm64; do
	os=${target%/*}
	arch=${target#*/}
	name=workyd_${version}_${os}_${arch}
	[ "$os" = windows ] && name=$name.exe
	CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -trimpath \
		-ldflags "-s -w -X main.version=$version" -o "$out/$name" ./cmd/workyd
done
cd "$out"
sha256sum workyd_* >SHA256SUMS
