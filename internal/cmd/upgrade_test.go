package cmd

import (
	"slices"
	"testing"
)

func TestUpgradeWith(t *testing.T) {
	scoop := "C:/Users/me/scoop/apps/hb/0.2.4/"
	for _, c := range []struct {
		goos, exe string
		files     []string
		want      string
	}{
		{"windows", scoop + "hb.exe", []string{scoop + "scoop-install.json", scoop + "scoop-manifest.json"}, "scoop update hb"},
		{"windows", scoop + "hb.exe", []string{scoop + "install.json", scoop + "manifest.json"}, "scoop update hb"},
		{"windows", "C:/Users/me/go/bin/hb.exe", nil, ""},
		{"windows", "C:/Users/me/AppData/Roaming/npm/node_modules/@aetherfield/hb/node_modules/@aetherfield/hb-win32-x64/bin/hb.exe", nil, "npm install -g @aetherfield/hb@latest"},
		{"linux", "/usr/lib/node_modules/@aetherfield/hb-linux-x64/bin/hb", nil, "npm install -g @aetherfield/hb@latest"},
		{"darwin", "/opt/homebrew/Cellar/hb/0.2.4/bin/hb", nil, "brew upgrade hb"},
		{"linux", "/home/linuxbrew/.linuxbrew/Cellar/hb/0.2.4/bin/hb", nil, "brew upgrade hb"},
		{"linux", "/usr/bin/hb", []string{"/usr/share/licenses/hb-bin"}, "用你的 AUR 助手更新 hb-bin，比如 yay -S hb-bin"},
		{"windows", "C:/Users/me/AppData/Local/Microsoft/WinGet/Packages/Aetherfield.hb_Microsoft.Winget.Source_8wekyb3d8bbwe/hb.exe", nil, "winget upgrade Aetherfield.hb"},
		{"linux", "/usr/bin/hb", []string{"/var/lib/dpkg/info/hb.list"}, "sudo apt update && sudo apt install hb；没加 hb 的 apt 源的，在上面的页面下载新的 .deb 安装"},
		{"linux", "/usr/bin/hb", []string{"/usr/share/licenses/hb"}, "在上面的页面下载新的 .rpm，再 sudo dnf install ./<文件名>"},
		{"linux", "/usr/local/bin/hb", []string{"/var/lib/dpkg/info/hb.list"}, ""},
		{"linux", "/usr/bin/hb", nil, ""},
		{"linux", "/usr/local/bin/hb", []string{"/usr/share/licenses/hb-bin"}, ""},
	} {
		got := upgradeWith(c.goos, c.exe, func(p string) bool { return slices.Contains(c.files, p) })
		if got != c.want {
			t.Errorf("%s %s: %q, want %q", c.goos, c.exe, got, c.want)
		}
	}
}
