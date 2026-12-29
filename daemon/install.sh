#!/bin/sh
# Installs workyd and workyctl on Linux or macOS.
#
#   curl -fsSL https://github.com/sirin-interact/worky/releases/latest/download/install.sh | sh
#
# WORKY_VERSION picks a version, such as 0.1.0. WORKY_BIN is the directory it
# goes to, ~/.local/bin by default. Run it again to update.
set -eu

# In a function, so that nothing runs when the download of this file is cut
# off half way.
main() {
	releases=${WORKY_RELEASES:-https://github.com/sirin-interact/worky/releases}
	bin=${WORKY_BIN:-$HOME/.local/bin}

	case $(uname -s) in
	Linux) os=linux ;;
	Darwin) os=darwin ;;
	*) fail "this is for Linux and macOS; on Windows, get the zip file from $releases" ;;
	esac
	case $(uname -m) in
	x86_64 | amd64) arch=amd64 ;;
	aarch64 | arm64) arch=arm64 ;;
	*) fail "there is no build for $(uname -m)" ;;
	esac

	version=${WORKY_VERSION:-}
	if [ -z "$version" ]; then
		# The address of the latest release leads to the one with its tag.
		version=$(curl -fsSLI -o /dev/null -w '%{url_effective}' "$releases/latest") || fail "cannot reach $releases"
		version=${version##*/}
	fi
	version=${version#v}
	case $version in
	[0-9]*) ;;
	*) fail "there is no release yet; a pre-release has to be named with WORKY_VERSION" ;;
	esac

	work=$(mktemp -d)
	trap 'rm -rf "$work"' EXIT
	name=workyd_${version}_${os}_${arch}
	for file in "$name.tar.gz" SHA256SUMS; do
		curl -fsSL -o "$work/$file" "$releases/download/v$version/$file" || fail "cannot download $file of version $version"
	done
	(
		cd "$work"
		grep " $name.tar.gz\$" SHA256SUMS >expected || exit 1
		if command -v sha256sum >/dev/null 2>&1; then
			sha256sum -c expected
		else
			shasum -a 256 -c expected
		fi
	) >/dev/null || fail "the download does not match its checksum"
	tar -xzf "$work/$name.tar.gz" -C "$work"

	mkdir -p "$bin"
	# Older releases only shipped the daemon. Replace each executable
	# atomically so a running process can finish with the old file.
	for program in workyd workyctl; do
		if [ "$program" = workyctl ] && [ ! -f "$work/$name/$program" ]; then
			continue
		fi
		cp "$work/$name/$program" "$bin/.$program.new"
		chmod 755 "$bin/.$program.new"
		mv -f "$bin/.$program.new" "$bin/$program"
		echo "$program $version is in $bin"
	done
	case ":$PATH:" in
	*":$bin:"*) ;;
	*) echo "$bin is not in your PATH" ;;
	esac
	case $("$bin/workyd" status 2>&1 || true) in
	*"is not running"*)
		echo "To have the system run it, and to connect another device with it:"
		echo "  $bin/workyd service install"
		echo "  $bin/workyd link"
		;;
	*)
		echo "A daemon that runs is still the old one. Restarting it ends the programs in its sessions:"
		echo "  $bin/workyd service restart"
		;;
	esac
}

fail() {
	echo "install: $1" >&2
	exit 1
}

main
