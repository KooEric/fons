class Fons < Formula
  desc "Query anything, from one binary: files, Postgres, MySQL, Redshift, Trino and more"
  homepage "https://github.com/KooEric/fons"
  version "0.2.0"
  license "Apache-2.0"

  on_macos do
    on_arm do
      url "https://github.com/KooEric/fons/releases/download/v0.2.0/fons_0.2.0_darwin_arm64.tar.gz"
      sha256 "b4f5f186cc088a1b866df13b90798ef0b9edb984a0b41aaf867709ffd52d8290"
    end
    on_intel do
      url "https://github.com/KooEric/fons/releases/download/v0.2.0/fons_0.2.0_darwin_amd64.tar.gz"
      sha256 "c795374fd633a5dd8c2a516daa2501e06c892909d2891f5b2c50cef638279d3a"
    end
  end

  on_linux do
    on_arm do
      url "https://github.com/KooEric/fons/releases/download/v0.2.0/fons_0.2.0_linux_arm64.tar.gz"
      sha256 "517c1051058f76e5644b1161441336945ced3ebcbf7128facc5d7e2e0be67f87"
    end
    on_intel do
      url "https://github.com/KooEric/fons/releases/download/v0.2.0/fons_0.2.0_linux_amd64.tar.gz"
      sha256 "b66b2666656c0b56b1dee4115ed93fffe5c1a5a5fa64ebc3cd1e65cc5569b7ef"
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
