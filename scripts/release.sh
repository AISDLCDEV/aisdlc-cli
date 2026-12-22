#!/bin/sh
# Builds the CLI release that the public site serves: static binaries for macOS, Linux and Windows, their
# SHA-256 sums and the installer. Usage: scripts/release.sh OUT_DIR [VERSION]   (VERSION defaults to config.Version)
# Writes OUT_DIR/install.sh and OUT_DIR/cli/{aisdlc_<os>_<arch>.tar.gz|.zip, SHA256SUMS.txt, VERSION.txt}.
set -eu
cd "$(dirname "$0")/.."
out="${1:?usage: scripts/release.sh OUT_DIR [VERSION]}"
version="${2:-$(sed -n 's/^var Version = "\(.*\)"$/\1/p' internal/config/config.go)}"
[ -n "$version" ] || { echo "release: cannot read config.Version" >&2; exit 1; }
mkdir -p "$out"
out=$(cd "$out" && pwd)
rm -rf "$out/cli"
mkdir -p "$out/cli"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

for target in darwin/amd64 darwin/arm64 linux/amd64 linux/arm64 windows/amd64 windows/arm64; do
	os=${target%/*}
	arch=${target#*/}
	bin=aisdlc
	[ "$os" = windows ] && bin=aisdlc.exe
	mkdir -p "$work/$os-$arch"
	CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -trimpath -buildvcs=false \
		-ldflags "-s -w -X github.com/aisdlcdev/aisdlc-cli/internal/config.Version=$version" \
		-o "$work/$os-$arch/$bin" ./cmd/aisdlc
	if [ "$os" = windows ]; then
		(cd "$work/$os-$arch" && zip -q -X "$out/cli/aisdlc_${os}_${arch}.zip" "$bin")
	else
		tar -czf "$out/cli/aisdlc_${os}_${arch}.tar.gz" -C "$work/$os-$arch" "$bin"
	fi
done

cd "$out/cli"
if command -v sha256sum >/dev/null 2>&1; then
	sha256sum aisdlc_* >SHA256SUMS.txt
else
	shasum -a 256 aisdlc_* >SHA256SUMS.txt
fi
echo "$version" >VERSION.txt
cd - >/dev/null
cp scripts/install.sh "$out/install.sh"
echo "aisdlc $version → $out"
