class Apigent < Formula
  desc "Saved API requests your AI agents can run without ever seeing the keys"
  homepage "https://github.com/bsreeram08/apigent"
  version "0.9.7"
  license "MIT"

  on_macos do
    if Hardware::CPU.arm?
      url "https://github.com/bsreeram08/apigent/releases/download/v0.9.7/apigent-darwin-arm64.tar.gz"
      sha256 "45acd6ebd965444636f765f2313abe1fc4ce5d1679f84c56562164e64f6cbcea"
    elsif Hardware::CPU.intel?
      url "https://github.com/bsreeram08/apigent/releases/download/v0.9.7/apigent-darwin-amd64.tar.gz"
      sha256 "d4a5608530089358df2040528a2960af7e0239f34558b4644f157d6e9ed73042"
    end
  end

  on_linux do
    if Hardware::CPU.arm? && Hardware::CPU.is_64_bit?
      url "https://github.com/bsreeram08/apigent/releases/download/v0.9.7/apigent-linux-arm64.tar.gz"
      sha256 "5befc19478d662769daee30f29407b79cf2249f447eff39a0d09c30ed54bef78"
    elsif Hardware::CPU.intel?
      url "https://github.com/bsreeram08/apigent/releases/download/v0.9.7/apigent-linux-amd64.tar.gz"
      sha256 "0bdfd621dbea7abf35c5ee7adc7522601c4848371ba6c39e0b81ce10f855f1b1"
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
