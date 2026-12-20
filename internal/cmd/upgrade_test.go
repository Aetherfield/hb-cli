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
		{"darwin", "/opt/homebrew/Cellar/hb/0.2.4/bin/hb", nil, "brew upgrade hb"},
		{"linux", "/home/linuxbrew/.linuxbrew/Cellar/hb/0.2.4/bin/hb", nil, "brew upgrade hb"},
		{"linux", "/usr/bin/hb", []string{"/usr/share/licenses/hb-bin"}, "用你的 AUR 助手更新 hb-bin，比如 yay -S hb-bin"},
		{"linux", "/usr/bin/hb", nil, ""},
		{"linux", "/usr/local/bin/hb", []string{"/usr/share/licenses/hb-bin"}, ""},
	} {
		got := upgradeWith(c.goos, c.exe, func(p string) bool { return slices.Contains(c.files, p) })
		if got != c.want {
			t.Errorf("%s %s: %q, want %q", c.goos, c.exe, got, c.want)
		}
	}
}
