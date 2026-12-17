class Apigent < Formula
  desc "Saved API requests your AI agents can run without ever seeing the keys"
  homepage "https://github.com/bsreeram08/apigent"
  version "0.9.6"
  license "MIT"

  on_macos do
    if Hardware::CPU.arm?
      url "https://github.com/bsreeram08/apigent/releases/download/v0.9.6/apigent-darwin-arm64.tar.gz"
      sha256 "5ff1026e4161f059f77bc584b2344e481cc3f82aa079559e08e625f90b38e570"
    elsif Hardware::CPU.intel?
      url "https://github.com/bsreeram08/apigent/releases/download/v0.9.6/apigent-darwin-amd64.tar.gz"
      sha256 "7047d32a0697281b18cb6694f022046fc07118b2fba83094e2b0780e234ad150"
    end
  end

  on_linux do
    if Hardware::CPU.arm? && Hardware::CPU.is_64_bit?
      url "https://github.com/bsreeram08/apigent/releases/download/v0.9.6/apigent-linux-arm64.tar.gz"
      sha256 "2884c107c937ca22909707d46d23dc08b9b6cbaac1400cd95a409f020513c929"
    elsif Hardware::CPU.intel?
      url "https://github.com/bsreeram08/apigent/releases/download/v0.9.6/apigent-linux-amd64.tar.gz"
      sha256 "d93dcb29502a5be375d0868b136527d35a0bef58f1ef6d4c53b070981dd8c148"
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
