class Fons < Formula
  desc "Query anything, from one binary: files, Postgres, MySQL, Redshift, Trino and more"
  homepage "https://github.com/KooEric/fons"
  version "0.4.0"
  license "Apache-2.0"

  on_macos do
    on_arm do
      url "https://github.com/KooEric/fons/releases/download/v0.4.0/fons_0.4.0_darwin_arm64.tar.gz"
      sha256 "d56b5456e7957aa71272d69128d6768511c704c43734787cfb09ef05b08f13ca"
    end
    on_intel do
      url "https://github.com/KooEric/fons/releases/download/v0.4.0/fons_0.4.0_darwin_amd64.tar.gz"
      sha256 "2d8d890701899689a89a6b5ca07a217963ac83d594236f2d509d9ca119754410"
    end
  end

  on_linux do
    on_arm do
      url "https://github.com/KooEric/fons/releases/download/v0.4.0/fons_0.4.0_linux_arm64.tar.gz"
      sha256 "8bb9b4f4061805f9ee448478b3fd002e42f47ff6a9fc1c3035bb62905fe2490a"
    end
    on_intel do
      url "https://github.com/KooEric/fons/releases/download/v0.4.0/fons_0.4.0_linux_amd64.tar.gz"
      sha256 "cae45001d79e3726d29fa34292ef888eae8dc1185bf5f76371b0c2fe23987200"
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
