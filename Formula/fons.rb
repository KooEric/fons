class Fons < Formula
  desc "Query anything, from one binary: files, Postgres, MySQL, Redshift, Trino and more"
  homepage "https://github.com/Meerkatia/fons"
  version "0.6.0"
  license "Apache-2.0"

  on_macos do
    on_arm do
      url "https://github.com/Meerkatia/fons/releases/download/v0.6.0/fons_0.6.0_darwin_arm64.tar.gz"
      sha256 "07bca60a0b4970a062e39f3cd4afd24f2e0aaef73377ae221f2e8af1b0a2eb6b"
    end
    on_intel do
      url "https://github.com/Meerkatia/fons/releases/download/v0.6.0/fons_0.6.0_darwin_amd64.tar.gz"
      sha256 "f6a0bfbe24fb7e468a8fafb4c1297c683a7480a5000465d2ee1f7da3f58ed39b"
    end
  end

  on_linux do
    on_arm do
      url "https://github.com/Meerkatia/fons/releases/download/v0.6.0/fons_0.6.0_linux_arm64.tar.gz"
      sha256 "3d42e3822c57f31aa23cb36026b1dd3b89968fa46bae9ac6a62563794fdec506"
    end
    on_intel do
      url "https://github.com/Meerkatia/fons/releases/download/v0.6.0/fons_0.6.0_linux_amd64.tar.gz"
      sha256 "35be88f5dc8205d97b1d88a29ad3f521c20ea9e2ac91a549c901b64ed3f708ce"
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
