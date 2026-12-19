package cmd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/zalando/go-keyring"
)

func TestNotifyCommands(t *testing.T) {
	t.Setenv("HB_HOME", t.TempDir())
	keyring.MockInit()
	status, pushes := http.StatusForbidden, 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["topic"] != "my-topic" || r.Header.Get("Authorization") != "Bearer tk_secret" {
			t.Errorf("pushed %v", body)
		}
		pushes++
		w.WriteHeader(status)
	}))
	defer srv.Close()
	add := func() (string, error) {
		root := NewRoot()
		var out strings.Builder
		root.SetOut(&out)
		root.SetErr(&out)
		root.SetIn(strings.NewReader(srv.URL + "/my-topic\r\ntk_secret\r\n"))
		root.SetArgs([]string{"notify", "add", "ntfy", "--secret-stdin"})
		err := root.Execute()
		return out.String(), err
	}
	if _, err := add(); err == nil || !strings.Contains(err.Error(), "没有保存") || strings.Contains(err.Error(), "my-topic") {
		t.Errorf("refused by the server: %v", err)
	}
	if out, _ := runCmd(t, "notify", "list"); !strings.Contains(out, "还没有加推送") {
		t.Errorf("saved all the same: %s", out)
	}
	status = http.StatusOK
	out, err := add()
	if err != nil {
		t.Fatal(err)
	}
	list, err := runCmd(t, "notify", "list")
	if err != nil || !strings.Contains(list, "ntfy") || !strings.Contains(list, "127.0.0.1") {
		t.Errorf("list: %s, %v", list, err)
	}
	if strings.Contains(out+list, "my-topic") || strings.Contains(out+list, "tk_secret") {
		t.Errorf("the address is shown:\n%s%s", out, list)
	}
	if pushes != 2 {
		t.Errorf("%d pushes", pushes)
	}
	if _, err := runCmd(t, "notify", "remove", "ntfy"); err != nil {
		t.Error(err)
	}
	if _, err := runCmd(t, "notify", "add", "sms"); err == nil {
		t.Error("sms was accepted")
	}
}
