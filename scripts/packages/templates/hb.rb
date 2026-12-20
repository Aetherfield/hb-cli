# Written by scripts/packages in Aetherfield/hb-cli; changes here are overwritten.
class Hb < Formula
  desc "LINUX DO red packets in the terminal: lafish, Unsnow, LDC and a few games"
  homepage "https://github.com/Aetherfield/hb-cli"
  version "{{.Version}}"
  license "MIT"

  on_macos do
    on_arm do
      url "{{.URL "darwin_arm64.tar.gz"}}"
      sha256 "{{.Sum "darwin_arm64.tar.gz"}}"
    end
    on_intel do
      url "{{.URL "darwin_amd64.tar.gz"}}"
      sha256 "{{.Sum "darwin_amd64.tar.gz"}}"
    end
  end

  on_linux do
    on_arm do
      url "{{.URL "linux_arm64.tar.gz"}}"
      sha256 "{{.Sum "linux_arm64.tar.gz"}}"
    end
    on_intel do
      url "{{.URL "linux_amd64.tar.gz"}}"
      sha256 "{{.Sum "linux_amd64.tar.gz"}}"
    end
  end

  def install
    bin.install "hb"
    pkgshare.install "docs", "internal" # the third-party notices and licences
    generate_completions_from_executable(bin/"hb", "completion")
  end

  test do
    ENV["HB_HOME"] = testpath/"hb"
    assert_match "hb version #{version}+", shell_output("#{bin}/hb --version")
  end
end
