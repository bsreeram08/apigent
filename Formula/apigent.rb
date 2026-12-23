class Apigent < Formula
  desc "Saved API requests your AI agents can run without ever seeing the keys"
  homepage "https://github.com/bsreeram08/apigent"
  version "0.9.10"
  license "MIT"

  on_macos do
    if Hardware::CPU.arm?
      url "https://github.com/bsreeram08/apigent/releases/download/v0.9.10/apigent-darwin-arm64.tar.gz"
      sha256 "8563fb04c78a415aadcf0b2dda5d995aea04e1dd8fcfed1791bd12fcc4863d4e"
    elsif Hardware::CPU.intel?
      url "https://github.com/bsreeram08/apigent/releases/download/v0.9.10/apigent-darwin-amd64.tar.gz"
      sha256 "cafaffed06087f7b38c8220b3b7336dda26d5c8275cc6c6d05a11ef8fe9d8829"
    end
  end

  on_linux do
    if Hardware::CPU.arm? && Hardware::CPU.is_64_bit?
      url "https://github.com/bsreeram08/apigent/releases/download/v0.9.10/apigent-linux-arm64.tar.gz"
      sha256 "4fd40dc0560c00f678387768c9823ac043821cadb3d6b372fb41f057a50995e9"
    elsif Hardware::CPU.intel?
      url "https://github.com/bsreeram08/apigent/releases/download/v0.9.10/apigent-linux-amd64.tar.gz"
      sha256 "24f08c17a506c88445a0adee71354a168d5e6280e81cd8a8e492280f906ac844"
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
