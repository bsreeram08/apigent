class Apigent < Formula
  desc "Saved API requests your AI agents can run without ever seeing the keys"
  homepage "https://github.com/bsreeram08/apigent"
  version "0.9.2"
  license "MIT"

  on_macos do
    if Hardware::CPU.arm?
      url "https://github.com/bsreeram08/apigent/releases/download/v0.9.2/apigent-darwin-arm64.tar.gz"
      sha256 "d893a471a832c1f3fb70c7da11c0ff2c024227a244c3c1a942ec4bd0a8109654"
    end
  end

  on_linux do
    if Hardware::CPU.arm? && Hardware::CPU.is_64_bit?
      url "https://github.com/bsreeram08/apigent/releases/download/v0.9.2/apigent-linux-arm64.tar.gz"
      sha256 "9c0346c46e97514eacb9b5262c972b39324874cfd53581e4ed3fa48006df5205"
    elsif Hardware::CPU.intel?
      url "https://github.com/bsreeram08/apigent/releases/download/v0.9.2/apigent-linux-amd64.tar.gz"
      sha256 "f234f74ed37f2fa81126ab13e8cecc246a6568d34d72820df406a3339dee6802"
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
