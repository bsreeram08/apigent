class Apigent < Formula
  desc "Saved API requests your AI agents can run without ever seeing the keys"
  homepage "https://github.com/bsreeram08/apigent"
  version "0.9.9"
  license "MIT"

  on_macos do
    if Hardware::CPU.arm?
      url "https://github.com/bsreeram08/apigent/releases/download/v0.9.9/apigent-darwin-arm64.tar.gz"
      sha256 "8b4a6d92289dc6f39347fa6e1a8a4115597b4dbd7bfe30b8dc3bac48a863da85"
    elsif Hardware::CPU.intel?
      url "https://github.com/bsreeram08/apigent/releases/download/v0.9.9/apigent-darwin-amd64.tar.gz"
      sha256 "6522251737961ac3a8e2131383850ff6a2a7e88d6f47060b51a4c2deeefc6baf"
    end
  end

  on_linux do
    if Hardware::CPU.arm? && Hardware::CPU.is_64_bit?
      url "https://github.com/bsreeram08/apigent/releases/download/v0.9.9/apigent-linux-arm64.tar.gz"
      sha256 "97488f62c5a32a7c14f803e716006ba72e7a829c2bd9f812a088f2e2c4c67931"
    elsif Hardware::CPU.intel?
      url "https://github.com/bsreeram08/apigent/releases/download/v0.9.9/apigent-linux-amd64.tar.gz"
      sha256 "348918e93e96d626ffafc19f624c843c929aa38be1a7b5198d7501a7b3605694"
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
