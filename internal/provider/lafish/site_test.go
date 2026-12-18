package lafish

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"hb/internal/auth"
	"hb/internal/httpx"
)

func TestCurrentSite(t *testing.T) {
	prod := Site{"https://hb.lafi.sh", "https://cap.lafi.sh"}
	for _, c := range []struct {
		origin, cap string
		want        Site
		bad         bool
	}{
		{want: prod},
		{origin: "https://hb.lafi.sh/", want: prod},
		{origin: "https://HB.lafi.sh:443", cap: "https://cap.lafi.sh", want: prod},
		{origin: "https://hb-dev.example.com", want: Site{Origin: "https://hb-dev.example.com"}},
		{origin: "http://127.0.0.1:4195", cap: "http://127.0.0.1:4187/", want: Site{"http://127.0.0.1:4195", "http://127.0.0.1:4187"}},
		{origin: "http://localhost:4195", want: Site{Origin: "http://localhost:4195"}},
		{origin: "http://[::1]:4195", want: Site{Origin: "http://[::1]:4195"}},
		{cap: "https://cap.evil.test", bad: true},                               // production's Cap stays its own
		{origin: "https://hb.lafi.sh", cap: "https://cap.evil.test", bad: true}, // the same, said outright
		{origin: "http://hb.lafi.sh", bad: true},
		{origin: "http://192.168.1.2:4195", bad: true},
		{origin: "http://127.0.0.1.evil.test", bad: true},
		{origin: "https://hb.lafi.sh@evil.test", bad: true},
		{origin: "https://hb-dev.example.com/api", bad: true},
		{origin: "https://hb-dev.example.com?x=1", bad: true},
		{origin: "ftp://hb-dev.example.com", bad: true},
		{origin: "hb-dev.example.com", bad: true},
	} {
		t.Setenv(EnvOrigin, c.origin)
		t.Setenv(EnvCapOrigin, c.cap)
		got, err := CurrentSite()
		if (err != nil) != c.bad || got != c.want {
			t.Errorf("origin=%q cap=%q: got %+v, %v", c.origin, c.cap, got, err)
		}
	}
}

// The registered provider follows the environment for everything it sends and
// shows, the session check included.
func TestProviderFollowsTheSite(t *testing.T) {
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		if r.Method == http.MethodPost && r.Header.Get("Origin") != "http://"+r.Host {
			t.Errorf("Origin=%q", r.Header.Get("Origin"))
		}
		_, _ = w.Write([]byte(`{"user":{"id":"u1","username":"dev"},"csrfToken":"c"}`))
	}))
	defer srv.Close()
	t.Setenv(EnvOrigin, srv.URL)
	l := &Lafish{HTTP: httpx.New()}
	s := auth.Session{Site: srv.URL, CSRF: "c", Cookies: []auth.Cookie{{Name: "hb_session", Value: "v"}}}
	if id, err := l.Whoami(context.Background(), s); err != nil || id.Username != "dev" {
		t.Fatalf("id=%+v err=%v", id, err)
	}
	if _, err := l.ClaimDirectWithHumanCheck(context.Background(), s, "a1", nil); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(paths, " "); got != "/api/session /api/activities/a1/claim" {
		t.Fatalf("paths=%s", got)
	}
	spec := l.LoginSpec()
	for _, u := range []string{spec.URL, spec.CookieURLs[0], spec.CSRFURL, spec.Token.CreateAt, DiscoveryCard{ID: "x"}.Link()} {
		if !strings.Contains(u, srv.URL) {
			t.Errorf("still points elsewhere: %s", u)
		}
	}
}

// Whatever a caller loaded, a session goes only to the site it was made on.
func TestASessionNeverReachesAnotherSite(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { calls++ }))
	defer srv.Close()
	l := &Lafish{HTTP: httpx.New(), API: srv.URL + "/api"}
	try := func(site string) {
		t.Helper()
		s := auth.Session{Site: site, Token: "hbp_" + strings.Repeat("a", 32)}
		if _, err := l.Whoami(context.Background(), s); err == nil {
			t.Error("the session check went out")
		}
		if _, err := l.GetActivity(context.Background(), s, "a1"); err == nil {
			t.Error("a read went out")
		}
		if _, err := l.ClaimDirectWithHumanCheck(context.Background(), s, "a1", nil); err == nil {
			t.Error("a claim went out")
		}
	}
	try("https://hb-dev.example.com") // a test session, on production
	t.Setenv(EnvOrigin, srv.URL)
	try("")                           // a production session, on a test site
	try("https://hb-dev.example.com") // another test site's
	if calls != 0 {
		t.Fatalf("%d requests were sent", calls)
	}
}

func TestCapMustBeTheSitesOwn(t *testing.T) {
	const site = "http://127.0.0.1:4195"
	challenge := func(capOrigin string) HumanCheckChallenge {
		c := packetChallenge()
		c.Endpoint = strings.Replace(c.Endpoint, "https://cap.lafi.sh", capOrigin, 1)
		return c
	}
	for _, c := range []struct {
		configured, offered string
		ok                  bool
	}{
		{"http://127.0.0.1:4187", "http://127.0.0.1:4187", true},
		{"http://127.0.0.1:4187", "http://127.0.0.1:4188", false},
		{"http://127.0.0.1:4187", "https://cap.lafi.sh", false},
		{"", "http://127.0.0.1:4187", false},
	} {
		t.Setenv(EnvOrigin, site)
		t.Setenv(EnvCapOrigin, c.configured)
		if err := challenge(c.offered).validateCap("a1"); (err == nil) != c.ok {
			t.Errorf("configured %q, offered %q: %v", c.configured, c.offered, err)
		}
	}
	t.Setenv(EnvOrigin, "")
	t.Setenv(EnvCapOrigin, "")
	if err := challenge("http://127.0.0.1:4187").validateCap("a1"); err == nil {
		t.Error("production took a local Cap")
	}
}

func TestSessionSiteIsSaved(t *testing.T) {
	b, _ := json.Marshal(auth.Session{Provider: "lafish"})
	if strings.Contains(string(b), "site") {
		t.Fatalf("a production session must look as it always did: %s", b)
	}
}
