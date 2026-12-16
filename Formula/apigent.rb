class Apigent < Formula
  desc "Saved API requests your AI agents can run without ever seeing the keys"
  homepage "https://github.com/bsreeram08/apigent"
  version "0.9.4"
  license "MIT"

  on_macos do
    if Hardware::CPU.arm?
      url "https://github.com/bsreeram08/apigent/releases/download/v0.9.4/apigent-darwin-arm64.tar.gz"
      sha256 "22e524a9c5bdd55012bf4dd659329b8d4155058101eb380700b626f8e4c9da0c"
    end
  end

  on_linux do
    if Hardware::CPU.arm? && Hardware::CPU.is_64_bit?
      url "https://github.com/bsreeram08/apigent/releases/download/v0.9.4/apigent-linux-arm64.tar.gz"
      sha256 "bb4e05520278517161a926370550f3a181740ffec776ace71d4e41a39b430d80"
    elsif Hardware::CPU.intel?
      url "https://github.com/bsreeram08/apigent/releases/download/v0.9.4/apigent-linux-amd64.tar.gz"
      sha256 "ab48207a1e7b26cc8553f4a498edd15bef76aca13f7141237702e51df1cd7278"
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
