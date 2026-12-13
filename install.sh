#!/bin/sh
# Install the latest fons release into ~/.local/bin (or $FONS_INSTALL_DIR).
#   curl -fsSL https://raw.githubusercontent.com/Meerkatia/fons/main/install.sh | sh
set -eu

repo="Meerkatia/fons"
dir="${FONS_INSTALL_DIR:-$HOME/.local/bin}"

case "$(uname -s)" in
  Linux) os=linux ;;
  Darwin) os=darwin ;;
  *) echo "fons: no release for $(uname -s); build from source (see README)" >&2; exit 2 ;;
esac
case "$(uname -m)" in
  x86_64 | amd64) arch=amd64 ;;
  arm64 | aarch64) arch=arm64 ;;
  *) echo "fons: no release for $(uname -m)" >&2; exit 2 ;;
esac

tag="${FONS_VERSION:-$(curl -fsSL "https://api.github.com/repos/$repo/releases/latest" | sed -n 's/.*"tag_name": *"\([^"]*\)".*/\1/p' | head -n 1)}"
[ -n "$tag" ] || { echo "fons: could not find the latest release" >&2; exit 2; }
version="${tag#v}"
name="fons_${version}_${os}_${arch}"
base="https://github.com/$repo/releases/download/$tag"

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
curl -fsSL "$base/$name.tar.gz" -o "$tmp/$name.tar.gz"
curl -fsSL "$base/checksums.txt" -o "$tmp/checksums.txt"
(
  cd "$tmp"
  want="$(grep " $name.tar.gz\$" checksums.txt | cut -d' ' -f1)"
  if command -v sha256sum >/dev/null 2>&1; then got="$(sha256sum "$name.tar.gz" | cut -d' ' -f1)"
  else got="$(shasum -a 256 "$name.tar.gz" | cut -d' ' -f1)"; fi
  [ -n "$want" ] && [ "$want" = "$got" ] || { echo "fons: checksum mismatch" >&2; exit 2; }
  tar -xzf "$name.tar.gz"
)
mkdir -p "$dir"
install -m 0755 "$tmp/$name/fons" "$dir/fons"
for plugin in "$tmp/$name"/fons-*; do
  [ -f "$plugin" ] && install -m 0755 "$plugin" "$dir/$(basename "$plugin")"
done
echo "installed fons $version to $dir/fons"
case ":$PATH:" in *":$dir:"*) ;; *) echo "add $dir to your PATH" ;; esac
