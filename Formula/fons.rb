class Fons < Formula
  desc "Query anything, from one binary: files, Postgres, MySQL, Redshift, Trino and more"
  homepage "https://github.com/Meerkatia/fons"
  version "0.6.1"
  license "Apache-2.0"

  on_macos do
    on_arm do
      url "https://github.com/Meerkatia/fons/releases/download/v0.6.1/fons_0.6.1_darwin_arm64.tar.gz"
      sha256 "2d9ab119deed29ffe46785acfcd3e1bac8de9cf3d6ff6e9664f7e20c8b4f442a"
    end
    on_intel do
      url "https://github.com/Meerkatia/fons/releases/download/v0.6.1/fons_0.6.1_darwin_amd64.tar.gz"
      sha256 "a9eb0b0fe323be236252f838579e7a8493cc71b73b5ac43e8f5b71e5fff1aa03"
    end
  end

  on_linux do
    on_arm do
      url "https://github.com/Meerkatia/fons/releases/download/v0.6.1/fons_0.6.1_linux_arm64.tar.gz"
      sha256 "44298739ae5c114c4f8d74e77618de42d8cc0670e73a1a3c1609fab7607c231d"
    end
    on_intel do
      url "https://github.com/Meerkatia/fons/releases/download/v0.6.1/fons_0.6.1_linux_amd64.tar.gz"
      sha256 "b8a313a5f639ea60935785b8fa7c030cd66b04c01e4f9e9fa745d5ca603cc46b"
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
