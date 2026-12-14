class Apigent < Formula
  desc "Saved API requests your AI agents can run without ever seeing the keys"
  homepage "https://github.com/bsreeram08/apigent"
  version "0.9.3"
  license "MIT"

  on_macos do
    if Hardware::CPU.arm?
      url "https://github.com/bsreeram08/apigent/releases/download/v0.9.3/apigent-darwin-arm64.tar.gz"
      sha256 "e0d5346e9b881953adf46153c7ae8878da03ffe64ea94b0082ea5be45016312b"
    end
  end

  on_linux do
    if Hardware::CPU.arm? && Hardware::CPU.is_64_bit?
      url "https://github.com/bsreeram08/apigent/releases/download/v0.9.3/apigent-linux-arm64.tar.gz"
      sha256 "5734d0700d0ee4186a3fb5ca01c3b81b871138b3e0d02f584a285454ccae1a65"
    elsif Hardware::CPU.intel?
      url "https://github.com/bsreeram08/apigent/releases/download/v0.9.3/apigent-linux-amd64.tar.gz"
      sha256 "7210c9a93ce21fcd69d26d68a441c4ade4f0cb0fbd7002046b9e903d69ecef18"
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
