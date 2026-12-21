package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zalando/go-keyring"

	"hb/internal/auth"
	"hb/internal/capbridge"
	"hb/internal/httpx"
	"hb/internal/provider/lafish"
)

// TestDevSite runs hb's own commands against a real lafish on this computer
// (scripts/dev-site.mjs), not a fake of its API. It is skipped unless
// HB_DEV_SITE_SEED names the seed file. Packets are claimed once each, so run
// `node scripts/dev-site.mjs --seed` before another run.
func TestDevSite(t *testing.T) {
	path := os.Getenv("HB_DEV_SITE_SEED")
	if path == "" {
		t.Skip("HB_DEV_SITE_SEED is not set")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var seed struct {
		Origin, CapOrigin, Username, Token string
		Session                            struct {
			Cookies []auth.Cookie
			CSRF    string
		}
		Passwords struct{ Password, Shared string }
		Packets   map[string]string
	}
	if err := json.Unmarshal(raw, &seed); err != nil {
		t.Fatal(err)
	}
	if u, err := url.Parse(seed.Origin); err != nil || u.Hostname() != "127.0.0.1" {
		t.Fatalf("this test claims packets: it only runs against this computer, not %q", seed.Origin)
	}
	t.Setenv("HB_HOME", t.TempDir())
	t.Setenv(lafish.EnvOrigin, seed.Origin)
	t.Setenv(lafish.EnvCapOrigin, seed.CapOrigin)
	keyring.MockInit() // the person's own keychain is left alone
	t.Cleanup(func() { flagJSON = false })

	login := NewRoot()
	login.SetIn(strings.NewReader(seed.Token))
	login.SetOut(io.Discard)
	login.SetErr(io.Discard)
	login.SetArgs([]string{"login", "lafish", "--token-stdin"})
	if err := login.ExecuteContext(context.Background()); err != nil {
		t.Fatal(err)
	}

	l := &lafish.Lafish{HTTP: httpx.New()}
	s, err := loadSession("default", "lafish")
	if err != nil {
		t.Fatal(err)
	}
	// The site makes an account wait between tries at a 口令.
	waitCooldown := func(t *testing.T) {
		t.Helper()
		v, err := l.GetViewer(context.Background(), s)
		if err != nil {
			t.Fatal(err)
		}
		if c := v.AttemptCooldown; c != nil && c.NextAllowedAt > c.ServerTime {
			time.Sleep(time.Duration(c.NextAllowedAt-c.ServerTime+50) * time.Millisecond)
		}
	}
	ok := func(t *testing.T, want string, args ...string) {
		t.Helper()
		waitCooldown(t)
		out, err := runCmd(t, args...)
		if err != nil || !strings.Contains(out, want) {
			t.Fatalf("%v: err=%v, want %q in:\n%s", args, err, want, out)
		}
	}
	refused := func(t *testing.T, want string, args ...string) {
		t.Helper()
		waitCooldown(t)
		out, err := runCmd(t, args...)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("%v: err=%v, want %q; output:\n%s", args, err, want, out)
		}
	}

	t.Run("whoami", func(t *testing.T) { ok(t, seed.Username, "whoami", "lafish") })
	t.Run("square", func(t *testing.T) {
		sq, err := l.ListSquare(context.Background(), s, lafish.SquareOptions{})
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range sq.Items {
			if c.ID == seed.Packets["square"] {
				if !strings.HasPrefix(c.Link(), seed.Origin+"/🧧/") {
					t.Fatalf("link=%s", c.Link())
				}
				return
			}
		}
		t.Fatalf("the seeded packet is not among %d on the square", len(sq.Items))
	})
	t.Run("hb square", func(t *testing.T) { ok(t, packetLink(seed.Packets["square"]), "square", "--limit", "100") })
	t.Run("judge", func(t *testing.T) { judgeOnDevSite(t, ok, refused) })
	t.Run("claim direct", func(t *testing.T) {
		ok(t, "领到了：0.10", "claim", packetLink(seed.Packets["direct"]), "--yes")
	})
	t.Run("received", func(t *testing.T) {
		ok(t, "领到 0.10 LDC", "received")
		ok(t, packetLink(seed.Packets["direct"]), "received", "--status", "active", "--json")
		refused(t, "--status", "received", "--status", "draft")
	})
	t.Run("sent", func(t *testing.T) {
		ok(t, "一共发过", "sent")
		ok(t, `"items"`, "sent", "--status", "ended", "--json")
	})
	t.Run("withdraw", func(t *testing.T) {
		ok(t, "可用", "balance")
		refused(t, "cookie", "withdraw", "2", "--yes")
		web := auth.Session{Provider: "lafish", Cookies: seed.Session.Cookies, CSRF: seed.Session.CSRF, Site: seed.Origin}
		if err := auth.Save("web", web); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { flagProfile = "" })
		ok(t, "已发放", "withdraw", "2", "--yes", "--profile", "web")
		ok(t, "2.00 🐟  已发放", "balance", "--profile", "web")
	})
	t.Run("send", func(t *testing.T) { sendOnDevSite(t, ok, refused) })
	t.Run("claim with a wrong code", func(t *testing.T) {
		ok(t, "口令不对", "claim", seed.Packets["password"], "--code", "肯定不是这个", "--yes")
	})
	t.Run("claim with the code", func(t *testing.T) {
		ok(t, "领到了：0.10", "claim", seed.Packets["password"], "--code", seed.Passwords.Password, "--yes")
	})
	t.Run("redeem a shared code", func(t *testing.T) {
		ok(t, "领到了：0.10", "redeem", seed.Passwords.Shared, "--pick", "2", "--yes")
	})
	t.Run("redeem an unknown code", func(t *testing.T) {
		refused(t, "没有匹配到红包", "redeem", "没有这个口令", "--yes")
	})
	t.Run("tokens turned off", func(t *testing.T) {
		refused(t, "不允许用个人令牌", "claim", seed.Packets["noTokens"], "--yes")
	})
	t.Run("turnstile is left to the browser", func(t *testing.T) {
		refused(t, "turnstile", "claim", seed.Packets["turnstile"], "--yes")
	})
	// The person does the Cap check in their browser. This goes as far as the
	// site's Cap answering through the local page, then cancels.
	t.Run("cap", func(t *testing.T) {
		opened := false
		check := func(ctx context.Context, c lafish.HumanCheckChallenge) (string, error) {
			return capbridge.Solve(ctx, capbridge.Options{Origin: seed.CapOrigin, Endpoint: c.Endpoint, Open: func(page string) error {
				opened = true
				for _, step := range []string{"challenge", "cancel"} {
					u, _ := url.Parse(page)
					req, _ := http.NewRequest(http.MethodPost, page+step, nil)
					req.Header.Set("Origin", "http://"+u.Host)
					resp, err := http.DefaultClient.Do(req)
					if err != nil {
						return err
					}
					body, _ := io.ReadAll(resp.Body)
					resp.Body.Close()
					if resp.StatusCode/100 != 2 {
						t.Errorf("%s: HTTP %d %s", step, resp.StatusCode, body)
					}
				}
				return nil
			}})
		}
		_, err := l.ClaimDirectWithHumanCheck(context.Background(), s, seed.Packets["cap"], check)
		if !opened || err == nil || !strings.Contains(err.Error(), capbridge.ErrCanceled.Error()) {
			t.Fatalf("opened=%v err=%v", opened, err)
		}
	})
}

// judgeOnDevSite writes a 判定器 from nothing with the token, then lists it
// with the cookie.
func judgeOnDevSite(t *testing.T, ok, refused func(*testing.T, string, ...string)) {
	dir := filepath.Join(t.TempDir(), "猜口令")
	ok(t, "已新建", "judge", "init", dir)
	// its own each time: the site counts a day's new code by what it says
	js := filepath.Join(dir, "judge.js")
	edit := func(note string) {
		b, err := os.ReadFile(js)
		if err != nil {
			t.Fatal(err)
		}
		b = fmt.Appendf(b, "// %s %d\n", note, time.Now().UnixNano())
		if err := os.WriteFile(js, b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	edit("first")
	ok(t, "过了 3 个", "judge", "check", dir)
	ok(t, "第 1 版", "judge", "deploy", dir)
	m, err := readManifest(dir)
	if err != nil || m.ID == "" {
		t.Fatalf("judge.json: %+v %v", m, err)
	}
	edit("second")
	ok(t, "第 2 版", "judge", "deploy", dir)
	ok(t, m.ID, "judge", "mine")

	t.Chdir(dir)
	ok(t, "加 1.00 · 结清", "judge", "try", "--input", "HELLO world")
	ok(t, "还能再试 2 次", "judge", "try", m.ID, "--version", "1", "--input", "x", "--params", `{"answer":"8","reward":100,"tries":3}`)

	ok(t, "第 2 版", "judge", "pull", m.ID, "--dir", "back")
	for _, name := range []string{"judge.js", "tests.json"} {
		sent, _ := os.ReadFile(name)
		back, err := os.ReadFile(filepath.Join("back", name))
		if err != nil || !bytes.Equal(sent, back) {
			t.Errorf("%s came back different (%v)", name, err)
		}
	}
	ok(t, "第 2 版已撤回", "judge", "withdraw", m.ID, "--yes")
	ok(t, "能用第 1 版", "judge", "mine")
	refused(t, "个人令牌", "judge", "listing", m.ID, "--listed", "--yes")

	ok(t, "已放到", "judge", "pull", m.ID, "--dir", "copy", "--fork")
	if err := writeManifest("copy", judgeManifest{Name: "改版", BasedOn: "00000000-0000-4000-8000-000000000000"}); err != nil {
		t.Fatal(err)
	}
	refused(t, "basedOn", "judge", "deploy", "copy")

	old := claimSession
	cookie := devSiteCookie(t, "recipient")
	claimSession = func(context.Context) (lafishSession, error) {
		return lafishSession{&lafish.Lafish{HTTP: httpx.New()}, cookie}, nil
	}
	defer func() { claimSession = old }()
	ok(t, "公告：先别用", "judge", "notice", m.ID, "--text", "先别用")
	ok(t, "标记了过时", "judge", "notice", m.ID, "--outdated")
	ok(t, "在广场里", "judge", "listing", m.ID, "--listed", "--yes")
	ok(t, "不在广场里", "judge", "listing", m.ID, "--listed=false")
	// "back" holds the withdrawn version's code
	refused(t, "撤回的版本不能再部署", "judge", "deploy", "back", "--yes")
}

// devSiteCookie signs one of the local accounts in as a browser would, through the
// local site's stand-in for LINUX DO.
func devSiteCookie(t *testing.T, role string) auth.Session {
	t.Helper()
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar, Timeout: 30 * time.Second}
	resp, err := c.Get(lafish.Origin() + "/__local/full-app/login?role=" + role + "&returnTo=%2F")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	u, _ := url.Parse(lafish.Origin() + "/api/session")
	s := auth.Session{Provider: "lafish", Site: lafish.Origin()}
	for _, k := range jar.Cookies(u) {
		s.Cookies = append(s.Cookies, auth.Cookie{Name: k.Name, Value: k.Value, Domain: u.Hostname(), Path: "/"})
	}
	if s.CSRF, err = (&lafish.Lafish{HTTP: httpx.New()}).FetchCSRF(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	return s
}
