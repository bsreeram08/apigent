class Apigent < Formula
  desc "Saved API requests your AI agents can run without ever seeing the keys"
  homepage "https://github.com/bsreeram08/apigent"
  version "0.9.11"
  license "MIT"

  on_macos do
    if Hardware::CPU.arm?
      url "https://github.com/bsreeram08/apigent/releases/download/v0.9.11/apigent-darwin-arm64.tar.gz"
      sha256 "c62c58fa0daaf3de934bd50a94b96a1e6ac632e46fbcc9545f3747f1115d77fd"
    elsif Hardware::CPU.intel?
      url "https://github.com/bsreeram08/apigent/releases/download/v0.9.11/apigent-darwin-amd64.tar.gz"
      sha256 "0364bc6665d88bb01286c866b27d5e4041a45d93669a9a954f800cee6a59889f"
    end
  end

  on_linux do
    if Hardware::CPU.arm? && Hardware::CPU.is_64_bit?
      url "https://github.com/bsreeram08/apigent/releases/download/v0.9.11/apigent-linux-arm64.tar.gz"
      sha256 "93c4633682217546da1f9b69d5fe2a7940f51c9a2972beca9284343389a14548"
    elsif Hardware::CPU.intel?
      url "https://github.com/bsreeram08/apigent/releases/download/v0.9.11/apigent-linux-amd64.tar.gz"
      sha256 "6dc0fe8e2bebd12d0de13fa18094eb3ae30845e2f4c1431acde297cb7dff63d0"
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
