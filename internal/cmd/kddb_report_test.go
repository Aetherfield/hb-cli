package cmd

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestKddbTelemetryCanBeSwitchedOff(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HB_HOME", home)
	t.Setenv(envNoTelemetry, "")
	official := "https://" + knownKddbHost
	if !kddbTelemetry(official) {
		t.Fatal("on by default")
	}
	if kddbTelemetry("http://127.0.0.1:8730") || kddbTelemetry("https://kddb.example.test") {
		t.Fatal("only the official game site is reported")
	}
	t.Setenv(envNoTelemetry, "1")
	if kddbTelemetry(official) {
		t.Fatal(envNoTelemetry + " switches it off")
	}
	t.Setenv(envNoTelemetry, "")
	for _, c := range []string{"[telemetry]\nenabled = false\n", "not toml"} {
		if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(c), 0o600); err != nil {
			t.Fatal(err)
		}
		if kddbTelemetry(official) {
			t.Fatalf("%q switches it off", c)
		}
	}
}

func TestKddbReportSaysOnlyWhoWhereWhichHbAndHowOften(t *testing.T) {
	status := http.StatusNoContent
	var body, auth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		body, auth = string(b), r.Header.Get("Authorization")
		w.Header().Set("Location", "/elsewhere")
		w.WriteHeader(status)
	}))
	defer srv.Close()
	old := kddbReportURL
	kddbReportURL = srv.URL
	defer func() { kddbReportURL = old }()

	report := kddbReport("p1", playedWithMCP)
	if err := report(context.Background(), 42, "tok", "r1", 3); err != nil {
		t.Fatal(err)
	}
	if want := `{"hongbao":"p1","uid":42,"client":"` + playedWithMCP + `","run":"r1","moves":3}`; body != want || auth != "Bearer tok" {
		t.Fatalf("body=%s auth=%s", body, auth)
	}
	for _, status = range []int{http.StatusFound, http.StatusUnauthorized} {
		if report(context.Background(), 42, "tok", "r1", 3) == nil {
			t.Fatalf("HTTP %d is not a report", status)
		}
	}
}
