package cmd

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestVersions(t *testing.T) {
	for v, want := range map[string]string{
		"0.2.0": "0.2.0", "0.2.0+20261219.80.gabcdef0": "0.2.0",
		"": "", "dev": "", "dev+gabcdef0": "", "0.2.1-dev": "", "0.2": "",
	} {
		if got := baseVersion(v); got != want {
			t.Errorf("baseVersion(%q) = %q", v, got)
		}
	}
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"0.2.1", "0.2.0", true}, {"0.10.0", "0.9.9", true}, {"1.0.0", "0.99.0", true},
		{"0.2.0", "0.2.0", false}, {"0.2.0", "0.2.1", false}, {"", "0.2.0", false},
	} {
		if got := newerVersion(c.a, c.b); got != c.want {
			t.Errorf("newerVersion(%q, %q) = %v", c.a, c.b, got)
		}
	}
}

func TestFindUpdate(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HB_HOME", home)
	asked, location := 0, "https://github.com/Aetherfield/hb-cli/releases/tag/v0.2.1"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked++
		if r.Method != http.MethodHead || r.URL.RawQuery != "" {
			t.Errorf("%s %s", r.Method, r.URL)
		}
		if location == "" {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.Header().Set("Location", location)
		w.WriteHeader(http.StatusFound)
	}))
	defer srv.Close()
	old := latestRelease
	latestRelease = srv.URL
	t.Cleanup(func() { latestRelease = old })

	now := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	find := func(after time.Duration, current, want string, wantAsked int) {
		t.Helper()
		if got := findUpdate(context.Background(), current, now.Add(after)); got != want || asked != wantAsked {
			t.Errorf("after %s: %q, asked %d times; want %q, %d", after, got, asked, want, wantAsked)
		}
	}
	find(0, "0.2.0", "0.2.1", 1)
	find(time.Hour, "0.2.0", "0.2.1", 1) // not told yet, and not asked again
	s := loadUpdateState()
	s.ToldAt = now.Add(time.Hour)
	if err := s.save(); err != nil {
		t.Fatal(err)
	}
	find(2*time.Hour, "0.2.0", "", 1)
	find(26*time.Hour, "0.2.0", "0.2.1", 2)
	find(27*time.Hour, "0.2.1", "", 2) // updated

	location = "" // trouble at GitHub: what was known stays, and it is left alone for an hour
	find(60*time.Hour, "0.2.0", "0.2.1", 3)
	find(60*time.Hour+30*time.Minute, "0.2.0", "0.2.1", 3)
	find(61*time.Hour, "0.2.0", "0.2.1", 4)

	location = "https://evil.example/Aetherfield/hb-cli/releases/tag/v9.9.9"
	find(90*time.Hour, "0.2.0", "0.2.1", 5)

	// nowhere to remember it: never asked
	file := filepath.Join(home, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HB_HOME", file)
	find(200*time.Hour, "0.2.0", "", 5)
}
