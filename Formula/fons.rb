class Fons < Formula
  desc "Query anything, from one binary: files, Postgres, MySQL, Redshift, Trino and more"
  homepage "https://github.com/KooEric/fons"
  version "0.5.0"
  license "Apache-2.0"

  on_macos do
    on_arm do
      url "https://github.com/KooEric/fons/releases/download/v0.5.0/fons_0.5.0_darwin_arm64.tar.gz"
      sha256 "f8eba9ab45696b47c8a48e4f4461a130c398f060bada44c2f2f2cc1547b41f57"
    end
    on_intel do
      url "https://github.com/KooEric/fons/releases/download/v0.5.0/fons_0.5.0_darwin_amd64.tar.gz"
      sha256 "33ed70cc2a1ea6ee5b7be35779d63cc5844a46838fa34c00ebd35a5c3b0e8127"
    end
  end

  on_linux do
    on_arm do
      url "https://github.com/KooEric/fons/releases/download/v0.5.0/fons_0.5.0_linux_arm64.tar.gz"
      sha256 "7db13da1f8d8237c2c7266e38326ce5662a4293b6815ea8bcc7bd3b0daf25fe9"
    end
    on_intel do
      url "https://github.com/KooEric/fons/releases/download/v0.5.0/fons_0.5.0_linux_amd64.tar.gz"
      sha256 "eef8405a91f26d13650df112561e76ced2abad8b5bda4d3d4eac774505780110"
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
