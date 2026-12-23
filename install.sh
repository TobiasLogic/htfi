#!/bin/sh
set -eu

main() {
  releases="${HTFI_RELEASES:-https://github.com/TobiasLogic/htfi/releases}"
  dir="${HTFI_INSTALL_DIR:-$HOME/.local/bin}"

  case "$(uname -s)" in
    Linux) os=linux ;;
    Darwin) os=darwin ;;
    *) fail "This script is for Linux and macOS. On Windows, follow https://cloud.htfibuilds.com/docs" ;;
  esac
  case "$(uname -m)" in
    x86_64 | amd64) arch=amd64 ;;
    aarch64 | arm64) arch=arm64 ;;
    *) fail "htfi has no build for $(uname -m)" ;;
  esac
  command -v curl >/dev/null || fail "curl isn't installed"

  if [ -n "${HTFI_VERSION:-}" ]; then
    from="$releases/download/$HTFI_VERSION"
  else
    from="$releases/latest/download"
  fi
  file="htfi_${os}_${arch}.tar.gz"

  tmp=$(mktemp -d)
  trap 'rm -rf "$tmp"' EXIT
  trap 'exit 1' HUP INT TERM
  curl -fsSL --retry 3 -o "$tmp/$file" "$from/$file" || fail "Couldn't download $from/$file"
  curl -fsSL --retry 3 -o "$tmp/checksums.txt" "$from/checksums.txt" || fail "Couldn't download $from/checksums.txt"

  want=$(awk -v f="$file" '$2 == f || $2 == "*" f { print $1 }' "$tmp/checksums.txt")
  if command -v sha256sum >/dev/null; then
    got=$(sha256sum "$tmp/$file" | awk '{ print $1 }')
  else
    got=$(shasum -a 256 "$tmp/$file" | awk '{ print $1 }')
  fi
  if [ -z "$want" ] || [ "$got" != "$want" ]; then
    fail "$file doesn't match its checksum, so it wasn't installed"
  fi

  tar -xzf "$tmp/$file" -C "$tmp" htfi
  chmod 755 "$tmp/htfi"
  version=$("$tmp/htfi" version) || fail "htfi doesn't start on this machine, so it wasn't installed"
  { mkdir -p "$dir" && mv "$tmp/htfi" "$dir/.htfi-new" && mv "$dir/.htfi-new" "$dir/htfi"; } 2>/dev/null ||
    fail "Can't write to $dir. Set HTFI_INSTALL_DIR to another folder"

  echo "Installed $version in $dir"
  case ":$PATH:" in
    *":$dir:"*) echo "Next: htfi login" ;;
    *)
      echo
      echo "$dir isn't on your PATH yet. Add this line to your shell's startup file, then open a new terminal:"
      echo "  export PATH=\"$dir:\$PATH\""
      ;;
  esac
}

fail() {
  echo "error: $1" >&2
  exit 1
}

main
