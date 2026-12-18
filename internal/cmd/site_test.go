package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zalando/go-keyring"

	"hb/internal/auth"
	"hb/internal/provider/lafish"
)

// Logging in to a test site, reading it back and logging out leave the real
// site's saved login alone, and each site sees only its own.
func TestLoginIsKeptPerSite(t *testing.T) {
	t.Setenv("HB_HOME", t.TempDir())
	keyring.MockInit()
	prodToken, devToken := "hbp_"+strings.Repeat("p", 32), "hbp_"+strings.Repeat("d", 32)
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Header.Get("Authorization"))
		_, _ = w.Write([]byte(`{"user":{"id":"u1","username":"devuser"}}`))
	}))
	defer srv.Close()
	if err := auth.Save("default", auth.Session{Provider: "lafish", Token: prodToken}); err != nil {
		t.Fatal(err)
	}

	t.Setenv(lafish.EnvOrigin, srv.URL)
	if _, err := loadSession("default", "lafish"); !errors.Is(err, auth.ErrNoSession) {
		t.Fatalf("the test site must start logged out, got %v", err)
	}
	run := func(stdin string, args ...string) (string, string) {
		t.Helper()
		root := NewRoot()
		var out, errOut bytes.Buffer
		root.SetIn(strings.NewReader(stdin))
		root.SetOut(&out)
		root.SetErr(&errOut)
		root.SetArgs(args)
		if err := root.ExecuteContext(context.Background()); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, errOut.String())
		}
		return out.String(), errOut.String()
	}
	run(devToken, "login", "lafish", "--token-stdin")
	if s, err := loadSession("default", "lafish"); err != nil || s.Token != devToken || s.Site != srv.URL {
		t.Fatalf("got %+v, %v", s, err)
	}
	out, errOut := run("", "--json", "whoami", "lafish")
	flagJSON = false
	if !json.Valid([]byte(out)) || !strings.Contains(out, "devuser") {
		t.Fatalf("stdout must stay JSON: %s", out)
	}
	if !strings.Contains(errOut, "测试站") || !strings.Contains(errOut, srv.URL) {
		t.Fatalf("the test site must be said on stderr: %q", errOut)
	}
	run("", "logout", "lafish")
	if _, err := loadSession("default", "lafish"); !errors.Is(err, auth.ErrNoSession) {
		t.Fatalf("still logged in: %v", err)
	}

	t.Setenv(lafish.EnvOrigin, "")
	if s, err := loadSession("default", "lafish"); err != nil || s.Token != prodToken {
		t.Fatalf("the real login was touched: %+v, %v", s, err)
	}
	for _, a := range seen {
		if strings.Contains(a, prodToken) {
			t.Fatal("the real token reached the test site")
		}
	}
}

func TestABadSiteStopsEveryCommand(t *testing.T) {
	t.Setenv("HB_HOME", t.TempDir())
	t.Setenv(lafish.EnvOrigin, "http://hb.example.com")
	if _, err := runCmd(t, "whoami", "lafish"); err == nil || !strings.Contains(err.Error(), lafish.EnvOrigin) {
		t.Fatalf("err=%v", err)
	}
}

func TestExtensionLoginIsRefusedOnATestSite(t *testing.T) {
	t.Setenv("HB_HOME", t.TempDir())
	t.Setenv(lafish.EnvOrigin, "http://127.0.0.1:4195")
	if _, err := runCmd(t, "login", "lafish", "--method", "ext"); err == nil || !strings.Contains(err.Error(), "--method token") {
		t.Fatalf("err=%v", err)
	}
}

func TestMCPLimitsAreKeptPerSite(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HB_HOME", home)
	if got, err := mcpHome(); err != nil || got != home {
		t.Fatalf("%s, %v", got, err)
	}
	t.Setenv(lafish.EnvOrigin, "http://127.0.0.1:4195")
	if got, err := mcpHome(); err != nil || got != filepath.Join(home, "sites", "127.0.0.1_4195") {
		t.Fatalf("%s, %v", got, err)
	}
}
