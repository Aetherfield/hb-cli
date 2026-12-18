package cmd

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/zalando/go-keyring"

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
		Passwords                          struct{ Password, Shared string }
		Packets                            map[string]string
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
	t.Run("claim direct", func(t *testing.T) {
		ok(t, "领到了：0.10", "claim", packetLink(seed.Packets["direct"]), "--yes")
	})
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
