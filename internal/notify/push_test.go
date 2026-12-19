package notify

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zalando/go-keyring"
)

func TestMain(m *testing.M) {
	keyring.MockInit() // never the person's own
	os.Exit(m.Run())
}

func TestChannelAddress(t *testing.T) {
	for _, c := range []struct {
		kind, address, token string
		base, key            string // "" for a refusal
	}{
		{Ntfy, " https://ntfy.sh/my-topic ", "", "https://ntfy.sh", "my-topic"},
		{Ntfy, "https://me.example/ntfy/my-topic/", "tk_1", "https://me.example/ntfy", "my-topic"},
		{Ntfy, "http://192.168.1.5:8080/t", "", "http://192.168.1.5:8080", "t"},
		{Ntfy, "http://localhost/t", "", "http://localhost", "t"},
		{Bark, "https://api.day.app/AbCdEf123456/", "", "https://api.day.app", "AbCdEf123456"},
		{Bark, "https://api.day.app/AbCdEf123456/这里改成你自己的推送内容", "", "https://api.day.app", "AbCdEf123456"},
		{Ntfy, "http://ntfy.sh/t", "", "", ""},
		{Ntfy, "https://ntfy.sh", "", "", ""},
		{Ntfy, "https://ntfy.sh/a b", "", "", ""},
		{Ntfy, "https://u:p@ntfy.sh/t", "", "", ""},
		{Ntfy, "https://ntfy.sh/t?auth=x", "", "", ""},
		{Ntfy, "https://ntfy.sh/t", "a\r\nb", "", ""},
		{Ntfy, "ntfy.sh/t", "", "", ""},
		{Bark, "https://api.day.app/", "", "", ""},
		{Bark, "https://api.day.app/AbCdEf123456", "x", "", ""},
		{"sms", "https://a.example/b", "", "", ""},
	} {
		got, err := NewChannel(c.kind, c.address, c.token)
		if (err != nil) != (c.key == "") || got.base != c.base || got.key != c.key {
			t.Errorf("%s %q: %q %q, %v", c.kind, c.address, got.base, got.key, err)
		}
	}
}

func TestPush(t *testing.T) {
	var path, access string
	var body map[string]any
	status := http.StatusOK
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		path, access, body = r.URL.Path, r.Header.Get("Authorization"), nil
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		w.Header().Set("Location", "https://elsewhere.example/")
		w.WriteHeader(status)
	}))
	defer srv.Close()
	m := Message{Title: "hb · 包", Body: "口令", Link: "https://hb.lafi.sh/x"}

	n, err := NewChannel(Ntfy, srv.URL+"/my-topic", "tk_secret")
	if err != nil {
		t.Fatal(err)
	}
	if err := n.Push(context.Background(), m); err != nil {
		t.Fatal(err)
	}
	if path != "/" || access != "Bearer tk_secret" || body["topic"] != "my-topic" || body["message"] != "口令" || body["title"] != m.Title || body["click"] != m.Link {
		t.Errorf("ntfy: %s %s %v", path, access, body)
	}

	b, err := NewChannel(Bark, srv.URL+"/DeviceKey123", "")
	if err != nil {
		t.Fatal(err)
	}
	m.Link = "file:///etc/passwd"
	if err := b.Push(context.Background(), m); err != nil {
		t.Fatal(err)
	}
	if path != "/push" || access != "" || body["device_key"] != "DeviceKey123" || body["body"] != "口令" || body["url"] != nil {
		t.Errorf("bark: %s %s %v", path, access, body)
	}

	for _, status = range []int{301, 400, 403, 429, 500} {
		calls = 0
		for _, c := range []Channel{n, b} {
			err := c.Push(context.Background(), m)
			if err == nil {
				t.Errorf("HTTP %d is no error", status)
				continue
			}
			hidden(t, err.Error())
		}
		if calls != 2 {
			t.Errorf("HTTP %d: %d requests", status, calls)
		}
	}
	srv.Close()
	for _, c := range []Channel{n, b} {
		if err := c.Push(context.Background(), m); err == nil {
			t.Error("no server is no error")
		} else {
			hidden(t, err.Error())
		}
	}
}

func hidden(t *testing.T, s string) {
	t.Helper()
	for _, secret := range []string{"my-topic", "tk_secret", "DeviceKey123"} {
		if strings.Contains(s, secret) {
			t.Errorf("%q gives away %s", s, secret)
		}
	}
}

func TestSavedChannels(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HB_HOME", home)
	if list, err := Channels(); err != nil || len(list) != 0 {
		t.Fatalf("at first: %v, %v", list, err)
	}
	n, _ := NewChannel(Ntfy, "https://me.example/ntfy/my-topic", "tk_secret")
	b, _ := NewChannel(Bark, "https://api.day.app/DeviceKey123", "")
	old, _ := NewChannel(Ntfy, "https://ntfy.sh/older", "")
	for _, c := range []Channel{old, b, n} {
		if err := Save(c); err != nil {
			t.Fatal(err)
		}
	}
	list, err := Channels()
	if err != nil || len(list) != 2 || list[0] != b || list[1] != n {
		t.Fatalf("%+v, %v", list, err)
	}
	file, err := os.ReadFile(filepath.Join(home, "notify.json"))
	if err != nil {
		t.Fatal(err)
	}
	hidden(t, string(file))
	// one lost address does not stop the other
	if err := keyring.Delete("hb-cli", "notify:notify:ntfy"); err != nil {
		t.Fatal(err)
	}
	if list, err := Channels(); err == nil || !strings.Contains(err.Error(), "hb notify add ntfy") || len(list) != 1 || list[0] != b {
		t.Errorf("with one address lost: %+v, %v", list, err)
	}
	if err := Remove(Ntfy); err != nil {
		t.Fatal(err)
	}
	if err := Remove(Ntfy); err == nil {
		t.Error("removed twice")
	}
	if list, err := Channels(); err != nil || len(list) != 1 || list[0] != b {
		t.Errorf("after removing: %+v, %v", list, err)
	}
}
