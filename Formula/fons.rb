class Fons < Formula
  desc "Query anything, from one binary: files, Postgres, MySQL, Redshift, Trino and more"
  homepage "https://github.com/KooEric/fons"
  version "0.1.1"
  license "Apache-2.0"

  on_macos do
    on_arm do
      url "https://github.com/KooEric/fons/releases/download/v0.1.1/fons_0.1.1_darwin_arm64.tar.gz"
      sha256 "a6a10fa1b496f49b6a6b9625603c39a5e026db29483ad094fe2f969800a31313"
    end
    on_intel do
      url "https://github.com/KooEric/fons/releases/download/v0.1.1/fons_0.1.1_darwin_amd64.tar.gz"
      sha256 "3359cea9f1c52d26d4847277347a21b4a945efee8e8396f4124839abd44b9f0b"
    end
  end

  on_linux do
    on_arm do
      url "https://github.com/KooEric/fons/releases/download/v0.1.1/fons_0.1.1_linux_arm64.tar.gz"
      sha256 "3e8879cf7c822104ce42d07d6ee25b8526e7944f5b0cbc2f6917f00eb5a1d049"
    end
    on_intel do
      url "https://github.com/KooEric/fons/releases/download/v0.1.1/fons_0.1.1_linux_amd64.tar.gz"
      sha256 "acf51cc0e4ab262202dedc635cc0c19d7bcf1ebab5fb1a015373a7f1928d647f"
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
