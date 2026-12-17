class Apigent < Formula
  desc "Saved API requests your AI agents can run without ever seeing the keys"
  homepage "https://github.com/bsreeram08/apigent"
  version "0.9.5"
  license "MIT"

  on_macos do
    if Hardware::CPU.arm?
      url "https://github.com/bsreeram08/apigent/releases/download/v0.9.5/apigent-darwin-arm64.tar.gz"
      sha256 "ed8cdbca9bd6563a02f02f7744f1933009b51b07f456552dff2de0996fdd93a4"
    elsif Hardware::CPU.intel?
      url "https://github.com/bsreeram08/apigent/releases/download/v0.9.5/apigent-darwin-amd64.tar.gz"
      sha256 "255b488208a95cd5ed820077a4446191e577dd62bc36d8b90c0847e87e6a9692"
    end
  end

  on_linux do
    if Hardware::CPU.arm? && Hardware::CPU.is_64_bit?
      url "https://github.com/bsreeram08/apigent/releases/download/v0.9.5/apigent-linux-arm64.tar.gz"
      sha256 "757eff5d8b37ed81cf513602a0b49e7fa894b144eee401c573d9a927bd12866b"
    elsif Hardware::CPU.intel?
      url "https://github.com/bsreeram08/apigent/releases/download/v0.9.5/apigent-linux-amd64.tar.gz"
      sha256 "86f1d5ac3a5f986a238d91dc3bef192274097fa0a403bccfdfaf42287f253c66"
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
