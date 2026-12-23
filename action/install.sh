#!/usr/bin/env bash
set -euo pipefail

case "${RUNNER_OS:-$(uname -s)}" in
  Linux) os=linux ;;
  macOS | Darwin) os=darwin ;;
  Windows | MINGW* | MSYS*) os=windows ;;
  *) echo "::error::htfi has no build for ${RUNNER_OS:-this OS}" && exit 1 ;;
esac
case "${RUNNER_ARCH:-$(uname -m)}" in
  X64 | x86_64 | amd64) arch=amd64 ;;
  ARM64 | arm64 | aarch64) arch=arm64 ;;
  *) echo "::error::htfi has no build for ${RUNNER_ARCH:-this CPU}" && exit 1 ;;
esac

ext=tar.gz
bin=htfi
if [ "$os" = windows ]; then
  ext=zip
  bin=htfi.exe
fi
asset="htfi_${os}_${arch}.${ext}"
if [ "${HTFI_VERSION:-latest}" = latest ]; then
  from="$HTFI_RELEASES/latest/download"
else
  from="$HTFI_RELEASES/download/$HTFI_VERSION"
fi

dest="${RUNNER_TEMP:-${TMPDIR:-/tmp}}/htfi-cli"
rm -rf "$dest"
mkdir -p "$dest"
curl -fsSL --retry 3 -o "$dest/$asset" "$from/$asset"
curl -fsSL --retry 3 -o "$dest/checksums.txt" "$from/checksums.txt"

want=$(awk -v a="$asset" '$2 == a || $2 == "*"a { print $1 }' "$dest/checksums.txt")
if [ -z "$want" ]; then
  echo "::error::checksums.txt has no line for $asset" && exit 1
fi
if command -v sha256sum >/dev/null; then
  got=$(sha256sum "$dest/$asset" | awk '{ print $1 }')
else
  got=$(shasum -a 256 "$dest/$asset" | awk '{ print $1 }')
fi
if [ "$got" != "$want" ]; then
  echo "::error::$asset doesn't match its checksum" && exit 1
fi

tar -xf "$dest/$asset" -C "$dest" "$bin"
chmod +x "$dest/$bin"
echo "$dest" >>"${GITHUB_PATH:-/dev/null}"
"$dest/$bin" version
