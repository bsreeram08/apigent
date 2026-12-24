class Apigent < Formula
  desc "Saved API requests your AI agents can run without ever seeing the keys"
  homepage "https://github.com/bsreeram08/apigent"
  version "0.9.12"
  license "MIT"

  on_macos do
    if Hardware::CPU.arm?
      url "https://github.com/bsreeram08/apigent/releases/download/v0.9.12/apigent-darwin-arm64.tar.gz"
      sha256 "57cdd0bcf71044e313e5903566f0499a770f52fa828a41114de4c8f695687702"
    elsif Hardware::CPU.intel?
      url "https://github.com/bsreeram08/apigent/releases/download/v0.9.12/apigent-darwin-amd64.tar.gz"
      sha256 "61486e5784158e7f9ffd1ade5109cb4485387ac64c5cc3b245c8d1f50dd60113"
    end
  end

  on_linux do
    if Hardware::CPU.arm? && Hardware::CPU.is_64_bit?
      url "https://github.com/bsreeram08/apigent/releases/download/v0.9.12/apigent-linux-arm64.tar.gz"
      sha256 "acaadc7729b10195bac2690ac940b42f70db6144f5a1ae528e14a53e74ca217a"
    elsif Hardware::CPU.intel?
      url "https://github.com/bsreeram08/apigent/releases/download/v0.9.12/apigent-linux-amd64.tar.gz"
      sha256 "873f09f18b74810d34ae7ca10b8b71073c60764441fab434f79135ba5206873f"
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
