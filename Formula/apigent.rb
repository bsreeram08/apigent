class Apigent < Formula
  desc "Saved API requests your AI agents can run without ever seeing the keys"
  homepage "https://github.com/bsreeram08/apigent"
  version "0.9.13"
  license "MIT"

  on_macos do
    if Hardware::CPU.arm?
      url "https://github.com/bsreeram08/apigent/releases/download/v0.9.13/apigent-darwin-arm64.tar.gz"
      sha256 "9d3e57f75d9ed37a408df9f6d444676ae1540e67ab7bcdd95b53d99f7e643d31"
    elsif Hardware::CPU.intel?
      url "https://github.com/bsreeram08/apigent/releases/download/v0.9.13/apigent-darwin-amd64.tar.gz"
      sha256 "c6cc0224dcfa81f7fa57de70cf62c7657d8e274b412e778fd7f8d165065c61cf"
    end
  end

  on_linux do
    if Hardware::CPU.arm? && Hardware::CPU.is_64_bit?
      url "https://github.com/bsreeram08/apigent/releases/download/v0.9.13/apigent-linux-arm64.tar.gz"
      sha256 "12a4aa12d951b290ecb24429e294ca185b1921434638ee0e6e7b099c8bae887f"
    elsif Hardware::CPU.intel?
      url "https://github.com/bsreeram08/apigent/releases/download/v0.9.13/apigent-linux-amd64.tar.gz"
      sha256 "edd11279c64cd9b1657e7cc7a5faf9cce558b19ba975cfbc2e78bfad7a87d2d5"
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
