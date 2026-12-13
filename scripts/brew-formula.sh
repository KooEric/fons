#!/bin/sh
# Print the Homebrew formula for one fons release, from the release's checksums.txt.
#   scripts/brew-formula.sh 0.1.0 dist/checksums.txt > Formula/fons.rb
# The release workflow commits it to this repository, which doubles as the tap:
#   brew tap Meerkatia/fons https://github.com/Meerkatia/fons && brew install Meerkatia/fons/fons
set -eu
version="$1"
sums="$2"
url="https://github.com/Meerkatia/fons/releases/download/v$version"

sha() {
  sha="$(grep " fons_${version}_$1.tar.gz\$" "$sums" | cut -d' ' -f1)"
  [ -n "$sha" ] || { echo "no checksum for $1 in $sums" >&2; exit 1; }
  echo "$sha"
}

cat <<RUBY
class Fons < Formula
  desc "Query anything, from one binary: files, Postgres, MySQL, Redshift, Trino and more"
  homepage "https://github.com/Meerkatia/fons"
  version "$version"
  license "Apache-2.0"

  on_macos do
    on_arm do
      url "$url/fons_${version}_darwin_arm64.tar.gz"
      sha256 "$(sha darwin_arm64)"
    end
    on_intel do
      url "$url/fons_${version}_darwin_amd64.tar.gz"
      sha256 "$(sha darwin_amd64)"
    end
  end

  on_linux do
    on_arm do
      url "$url/fons_${version}_linux_arm64.tar.gz"
      sha256 "$(sha linux_arm64)"
    end
    on_intel do
      url "$url/fons_${version}_linux_amd64.tar.gz"
      sha256 "$(sha linux_amd64)"
    end
  end

  def install
    bin.install "fons"
    bin.install "fons-snowflake"
    bin.install "fons-spark"
  end

  test do
    assert_match version.to_s, shell_output("#{bin}/fons version")
  end
end
RUBY
