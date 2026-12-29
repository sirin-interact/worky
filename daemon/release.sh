#!/bin/sh
# Builds workyd and workyctl for each supported system and includes their licenses.
# Usage: release.sh <version> <directory for the files>
set -eu

version=$1
mkdir -p "$2"
out=$(cd "$2" && pwd)
cd "$(dirname "$0")"

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

targets="windows/amd64 windows/arm64 linux/amd64 linux/arm64 darwin/amd64 darwin/arm64"

# Go links the packages it uses into the program, and their licenses ask to
# be passed on with it. Which ones it uses differs by system.
go mod download
for target in $targets; do
	GOOS=${target%/*} GOARCH=${target#*/} go list -deps \
		-f '{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}} {{.Dir}}{{end}}{{end}}' ./cmd/workyd ./cmd/workyctl >>"$work/linked"
done
sort -u "$work/linked" >"$work/modules"
[ -s "$work/modules" ]
{
	echo "workyd and workyctl contain the following software."
	echo
	echo "---- Go standard library ($(go env GOVERSION)) ----"
	echo
	cat "$(go env GOROOT)/LICENSE"
	while read -r path number dir; do
		file=$(find "$dir" -maxdepth 1 \( -iname 'licen[sc]e*' -o -iname 'copying*' \) | head -n 1)
		if [ -z "$file" ]; then
			echo "no license in $path" >&2
			exit 1
		fi
		echo
		echo "---- $path $number ----"
		echo
		cat "$file"
	done <"$work/modules"
} >"$work/THIRD_PARTY_LICENSES"

for target in $targets; do
	os=${target%/*}
	arch=${target#*/}
	name=workyd_${version}_${os}_${arch}
	mkdir "$work/$name"
	CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -trimpath \
		-ldflags "-s -w -X main.version=$version" -o "$work/$name/" ./cmd/workyd ./cmd/workyctl
	cp ../LICENSE README.md "$work/THIRD_PARTY_LICENSES" "$work/$name/"
	if [ "$os" = windows ]; then
		(cd "$work" && zip -qr "$out/$name.zip" "$name")
	else
		tar -czf "$out/$name.tar.gz" -C "$work" "$name"
	fi
done

cp install.sh "$out/"
cd "$out"
sha256sum workyd_* install.sh >SHA256SUMS
