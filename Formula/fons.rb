class Fons < Formula
  desc "Query anything, from one binary: files, Postgres, MySQL, Redshift, Trino and more"
  homepage "https://github.com/KooEric/fons"
  version "0.3.0"
  license "Apache-2.0"

  on_macos do
    on_arm do
      url "https://github.com/KooEric/fons/releases/download/v0.3.0/fons_0.3.0_darwin_arm64.tar.gz"
      sha256 "034ab6c38d5ab281e890c4639b029c64802f7e9e39f81b00ce8d43368d593b21"
    end
    on_intel do
      url "https://github.com/KooEric/fons/releases/download/v0.3.0/fons_0.3.0_darwin_amd64.tar.gz"
      sha256 "22acefcdcdd1120b49c0bb831ea618c65de92c7b53cf194ffe574a4671100577"
    end
  end

  on_linux do
    on_arm do
      url "https://github.com/KooEric/fons/releases/download/v0.3.0/fons_0.3.0_linux_arm64.tar.gz"
      sha256 "d664ec9bb37569d7224521e2f7c6ccdf6095d64075369f84c7406abcc7870ee5"
    end
    on_intel do
      url "https://github.com/KooEric/fons/releases/download/v0.3.0/fons_0.3.0_linux_amd64.tar.gz"
      sha256 "9be0eec26366d3a87ead82c1e44907a3b98e50910648bd1e3fab6b8afcbf23a9"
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
