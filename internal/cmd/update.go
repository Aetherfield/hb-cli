package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"hb/internal/httpx"
	"hb/internal/store"
	"hb/internal/ui"
)

// The line that says a newer hb is out. hb only says so: it never downloads or
// replaces itself.

const (
	envNoUpdateCheck = "HB_NO_UPDATE_CHECK"
	updateEvery      = 24 * time.Hour
	updateRetry      = time.Hour // after no answer
	updateTimeout    = 10 * time.Second
	updateGrace      = 2 * time.Second // how long a finished command may wait for the answer
)

// latestRelease answers with a redirect to the newest published release. That
// needs no token and no API quota. Tests replace it.
var latestRelease = "https://github.com/Aetherfield/hb-cli/releases/latest"

var (
	releaseRe    = regexp.MustCompile(`^(\d{1,5})\.(\d{1,5})\.(\d{1,5})$`)
	releaseTagRe = regexp.MustCompile(`^https://github\.com/Aetherfield/hb-cli/releases/tag/v(\d{1,5}\.\d{1,5}\.\d{1,5})$`)
)

// updateState is update.json in hb's directory.
type updateState struct {
	TriedAt   time.Time `json:"tried_at"`
	CheckedAt time.Time `json:"checked_at,omitzero"` // the last answer
	Latest    string    `json:"latest,omitempty"`
	ToldAt    time.Time `json:"told_at,omitzero"`
}

func updatePath() (string, error) {
	h, err := store.Home()
	if err != nil {
		return "", err
	}
	return filepath.Join(h, "update.json"), nil
}

func loadUpdateState() updateState {
	var s updateState
	if path, err := updatePath(); err == nil {
		if b, err := os.ReadFile(path); err == nil && json.Unmarshal(b, &s) != nil {
			return updateState{}
		}
	}
	return s
}

func (s updateState) save() error {
	path, err := updatePath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// baseVersion is the release this build is of; "" for a build that is none.
func baseVersion(v string) string {
	base, _, _ := strings.Cut(v, "+")
	if !releaseRe.MatchString(base) {
		return ""
	}
	return base
}

func newerVersion(a, b string) bool {
	x, y := releaseRe.FindStringSubmatch(a), releaseRe.FindStringSubmatch(b)
	if x == nil || y == nil {
		return false
	}
	for i := 1; i < len(x); i++ {
		m, _ := strconv.Atoi(x[i])
		n, _ := strconv.Atoi(y[i])
		if m != n {
			return m > n
		}
	}
	return false
}

func past(t time.Time, d time.Duration, now time.Time) bool {
	since := now.Sub(t)
	return since < 0 || since >= d // before: the clock was set back
}

// findUpdate looks for a newer release, once a day, and returns the one
// to tell of now, or "". Being told is also once a day.
func findUpdate(ctx context.Context, current string, now time.Time) string {
	s := loadUpdateState()
	if past(s.CheckedAt, updateEvery, now) && past(s.TriedAt, updateRetry, now) {
		s.TriedAt = now
		// Before asking: a slow or blocked GitHub must not be asked by every
		// command. And where this cannot be kept, do not ask at all.
		if s.save() != nil {
			return ""
		}
		if v, err := askLatest(ctx); err == nil {
			s.Latest, s.CheckedAt = v, now
			_ = s.save()
		}
	}
	if !past(s.ToldAt, updateEvery, now) || !newerVersion(s.Latest, current) {
		return ""
	}
	return s.Latest
}

func askLatest(ctx context.Context) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, updateTimeout)
	defer cancel()
	req, err := http.NewRequest(http.MethodHead, latestRelease, nil)
	if err != nil {
		return "", err
	}
	c := httpx.New()
	c.MaxRetries = 0
	resp, err := c.Do(ctx, req)
	if err != nil {
		return "", err
	}
	resp.Body.Close()
	m := releaseTagRe.FindStringSubmatch(resp.Header.Get("Location"))
	if m == nil {
		return "", errors.New("no release in the answer")
	}
	return m[1], nil
}

// updateFound carries the answer of the check running behind the command; nil
// when there is none.
var updateFound chan string

// startUpdateCheck looks behind the command, only for a person at a terminal
// with a released build.
func startUpdateCheck(cmd *cobra.Command) {
	current := baseVersion(Version)
	if current == "" || flagJSON || os.Getenv(envNoUpdateCheck) != "" || os.Getenv("CI") != "" ||
		!interactive() || !term.IsTerminal(int(os.Stderr.Fd())) {
		return
	}
	top := cmd
	for top.HasParent() && top.Parent().HasParent() {
		top = top.Parent()
	}
	switch top.Name() {
	case "mcp", "completion", cobra.ShellCompRequestCmd, cobra.ShellCompNoDescRequestCmd:
		return
	}
	if cfg, err := store.Load(); err != nil || !cfg.Update.Check {
		return
	}
	found := make(chan string, 1)
	updateFound = found
	// not the command's context: Ctrl-C is how hb watch usually ends
	go func() { found <- findUpdate(context.Background(), current, time.Now()) }()
}

// TellUpdate says, after a command, that a newer hb is out.
func TellUpdate() {
	if updateFound == nil {
		return
	}
	select {
	case latest := <-updateFound:
		if latest == "" {
			return
		}
		u := ui.For(os.Stderr)
		fmt.Fprintln(os.Stderr, "\n"+updateLine(u, latest, baseVersion(Version), howToUpgrade()))
		s := loadUpdateState()
		s.ToldAt = time.Now()
		_ = s.save()
	case <-time.After(updateGrace):
	}
}

func updateLine(u *ui.UI, latest, current, how string) string {
	line := u.Accent("hb v"+latest+" 出了") + u.Dim("（现在是 v"+current+"）：https://github.com/Aetherfield/hb-cli/releases/tag/v"+latest)
	if how != "" {
		line += "\n" + u.Dim("升级："+how)
	}
	return line
}

// upgradeWith is how to upgrade an hb that a package manager installed, or ""
// for one put there by hand. exe is the program's own path, links resolved.
func upgradeWith(goos, exe string, exists func(string) bool) string {
	dir := filepath.ToSlash(filepath.Dir(exe))
	switch {
	case strings.Contains(dir, "/node_modules/@aetherfield/hb-"):
		return "npm install -g @aetherfield/hb@latest"
	case goos == "windows":
		if strings.Contains(strings.ToLower(dir)+"/", "/winget/packages/aetherfield.hb_") {
			return "winget upgrade Aetherfield.hb"
		}
		// Scoop keeps these two beside every program; older ones named them without "scoop-"
		for _, p := range []string{"/scoop-", "/"} {
			if exists(dir+p+"install.json") && exists(dir+p+"manifest.json") {
				return "scoop update hb"
			}
		}
	case strings.Contains(dir, "/Cellar/hb/"):
		return "brew upgrade hb"
	case goos == "linux" && dir == "/usr/bin" && exists("/usr/share/licenses/hb-bin"):
		return "用你的 AUR 助手更新 hb-bin，比如 yay -S hb-bin"
	case goos == "linux" && dir == "/usr/bin" && exists("/var/lib/dpkg/info/hb.list"):
		return "sudo apt update && sudo apt install hb；没加 hb 的 apt 源的，在上面的页面下载新的 .deb 安装"
	case goos == "linux" && dir == "/usr/bin" && exists("/usr/share/licenses/hb"):
		return "在上面的页面下载新的 .rpm，再 sudo dnf install ./<文件名>"
	}
	return ""
}

func howToUpgrade() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	return upgradeWith(runtime.GOOS, exe, func(p string) bool { _, err := os.Stat(p); return err == nil })
}
