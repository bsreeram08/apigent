class Apigent < Formula
  desc "Saved API requests your AI agents can run without ever seeing the keys"
  homepage "https://github.com/bsreeram08/apigent"
  version "0.9.8"
  license "MIT"

  on_macos do
    if Hardware::CPU.arm?
      url "https://github.com/bsreeram08/apigent/releases/download/v0.9.8/apigent-darwin-arm64.tar.gz"
      sha256 "8b784d2c9d741974c2725b07bceb39138d324801232d9e74cb4fc08ff854e221"
    elsif Hardware::CPU.intel?
      url "https://github.com/bsreeram08/apigent/releases/download/v0.9.8/apigent-darwin-amd64.tar.gz"
      sha256 "fc012d7890c4285dc5b9a3174ab4566112d58d4fcef270c20267b79c3c5f2885"
    end
  end

  on_linux do
    if Hardware::CPU.arm? && Hardware::CPU.is_64_bit?
      url "https://github.com/bsreeram08/apigent/releases/download/v0.9.8/apigent-linux-arm64.tar.gz"
      sha256 "caa1d3dcfb6390f4b80ecbda07d435231ff82a1dec464d89758a37bc0b786c2d"
    elsif Hardware::CPU.intel?
      url "https://github.com/bsreeram08/apigent/releases/download/v0.9.8/apigent-linux-amd64.tar.gz"
      sha256 "183e4c6c9dc09cf4d5cf4d4ee6cd32ed27a63c05ecb320c383954e73163e76b2"
    end
  end

  def install
    bin.install Dir["apigent-*"].first => "apigent"
    # The pre-rename command name keeps working.
    bin.install_symlink "apigent" => "gurl"
  end

  test do
    system "#{bin}/apigent", "--version"
  end
end
