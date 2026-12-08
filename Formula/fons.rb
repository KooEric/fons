class Fons < Formula
  desc "Query anything, from one binary: files, Postgres, MySQL, Redshift, Trino and more"
  homepage "https://github.com/KooEric/fons"
  version "0.1.0"
  license "Apache-2.0"

  on_macos do
    on_arm do
      url "https://github.com/KooEric/fons/releases/download/v0.1.0/fons_0.1.0_darwin_arm64.tar.gz"
      sha256 "6c5c963890636616b5b2f2fb33166ff09ecb46716682c364007afbf6497604a8"
    end
    on_intel do
      url "https://github.com/KooEric/fons/releases/download/v0.1.0/fons_0.1.0_darwin_amd64.tar.gz"
      sha256 "f38c5c5243f2407d8ab5fd5834d56a7dddf5b04a542dde890b3b0cf6c22667ca"
    end
  end

  on_linux do
    on_arm do
      url "https://github.com/KooEric/fons/releases/download/v0.1.0/fons_0.1.0_linux_arm64.tar.gz"
      sha256 "59f47c0935c42d77e68fc5b4f8e812063aeccbdf1afb2c103e64e1027e714c61"
    end
    on_intel do
      url "https://github.com/KooEric/fons/releases/download/v0.1.0/fons_0.1.0_linux_amd64.tar.gz"
      sha256 "d32b97c3450bc880120f233340bc7f414e80a175919f9f67732c0711120b1ee3"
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
