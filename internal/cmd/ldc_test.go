package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zalando/go-keyring"

	"hb/internal/auth"
	"hb/internal/httpx"
	"hb/internal/ldc"
	"hb/internal/provider/lafish"
)

// ldcSite is a Credit with one application saved; it says what was paid.
func ldcSite(t *testing.T) *[]map[string]any {
	t.Helper()
	keyring.MockInit()
	t.Cleanup(func() { flagJSON = false })
	var paid []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/epay/api.php" {
			if r.URL.Query().Get("key") == "good" {
				w.WriteHeader(404)
				io.WriteString(w, `{"code":-1,"msg":"订单不存在或已完成"}`)
				return
			}
			w.WriteHeader(400)
			io.WriteString(w, `{"code":-1,"msg":"商户信息不存在"}`)
			return
		}
		var in map[string]any
		_ = json.NewDecoder(r.Body).Decode(&in)
		paid = append(paid, in)
		fmt.Fprintf(w, `{"error_msg":"","data":{"trade_no":"9","out_trade_no":%q}}`, in["out_trade_no"])
	}))
	t.Cleanup(srv.Close)
	t.Setenv("HB_HOME", t.TempDir())
	t.Setenv(ldc.EnvOrigin, srv.URL)
	old := findPerson
	findPerson = func(_ context.Context, name string) (*lafish.Person, error) {
		if strings.EqualFold(name, "neo") {
			return &lafish.Person{LinuxDoID: "1", Username: "Neo", DisplayName: "N\x1b[31meo"}, nil
		}
		return nil, nil
	}
	t.Cleanup(func() { findPerson = old })
	if _, err := addApp(t, "good"); err != nil {
		t.Fatal(err)
	}
	return &paid
}

func addApp(t *testing.T, secret string) (string, error) {
	root := NewRoot()
	var out strings.Builder
	root.SetIn(strings.NewReader(secret + "\n"))
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs([]string{"ldc", "add", "shop", "--client-id", "app", "--secret-stdin"})
	err := root.Execute()
	return out.String(), err
}

func setLimits(t *testing.T, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(os.Getenv("HB_HOME"), "config.toml"), []byte("[limits]\n"+text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestLDCAddChecksTheSecretFirst(t *testing.T) {
	ldcSite(t)
	if _, err := addApp(t, "wrong"); err == nil || !strings.Contains(err.Error(), "没有保存") {
		t.Fatal(err)
	}
	if out, err := runCmd(t, "ldc", "apps", "--json"); err != nil || strings.Contains(out, "good") || !strings.Contains(out, `"app"`) {
		t.Fatalf("%v %s", err, out)
	}
}

func TestLDCPay(t *testing.T) {
	paid := ldcSite(t)
	if _, err := runCmd(t, "ldc", "pay", "neo", "5"); err == nil || len(*paid) != 0 {
		t.Fatal("no terminal and no --yes: nothing is paid")
	}
	if _, err := runCmd(t, "ldc", "pay", "neo", "5", "--yes"); err == nil || !strings.Contains(err.Error(), "per_command") || len(*paid) != 0 {
		t.Fatalf("--yes needs a limit: %v", err)
	}
	setLimits(t, "per_command = 5\ndaily = 8\n")
	if _, err := runCmd(t, "ldc", "pay", "neo", "5.01", "--yes"); err == nil || len(*paid) != 0 {
		t.Fatal("over the limit")
	}
	out, err := runCmd(t, "ldc", "pay", "@neo", "5", "--yes", "--remark", "奶茶")
	if err != nil || !strings.Contains(out, "已付 5.00 LDC") || strings.Contains(out, "\x1b") {
		t.Fatalf("%v %q", err, out)
	}
	if p := (*paid)[0]; p["username"] != "Neo" || p["user_id"] != float64(1) || p["remark"] != "奶茶" {
		t.Fatalf("%v", p)
	}
	if _, err := runCmd(t, "ldc", "pay", "neo", "4", "--yes"); err == nil || !strings.Contains(err.Error(), "每日上限") || len(*paid) != 1 {
		t.Fatalf("the day's limit: %v", err)
	}
	if out, _ := runCmd(t, "ldc", "contacts"); !strings.Contains(out, "@Neo") {
		t.Errorf("someone paid is a contact: %s", out)
	}
	if out, _ := runCmd(t, "ldc", "order"); !strings.Contains(out, "已付") || !strings.Contains(out, "5.00") {
		t.Errorf("%s", out)
	}
	if _, err := runCmd(t, "ldc", "pay", "nobody", "1", "--yes"); err == nil || !strings.Contains(err.Error(), "--id") || len(*paid) != 1 {
		t.Fatalf("an unknown person: %v", err)
	}
}

func TestLDCTransferBetweenTwoPeople(t *testing.T) {
	paid := ldcSite(t) // "shop", nobody's yet
	setLimits(t, "per_command = 5\n")
	b, _ := ldc.Open()
	if err := b.SaveApp(ldc.App{Alias: "friend", ClientID: "app2"}, "good"); err != nil {
		t.Fatal(err)
	}
	refused := func(want string, args ...string) {
		t.Helper()
		n := len(*paid)
		if _, err := runCmd(t, append([]string{"ldc", "transfer"}, args...)...); err == nil || !strings.Contains(err.Error(), want) || len(*paid) != n {
			t.Errorf("%v: %v, paid %v", args, err, *paid)
		}
	}
	refused("--owner", "shop", "friend", "2", "--yes")
	refused("同一个应用", "shop", "shop", "2", "--yes")
	refused("没有叫", "shop", "other", "2", "--yes")
	refused("单笔上限", "shop", "friend", "6", "--yes")
	refused("要你确认", "shop", "friend", "2")
	if out, err := runCmd(t, "ldc", "transfer", "shop", "friend", "2", "--owner", "neo", "--yes"); err != nil || !strings.Contains(out, "已付 2.00 LDC 给 @Neo") {
		t.Fatalf("%v %s", err, out)
	}
	// the owner is remembered
	if _, err := runCmd(t, "ldc", "transfer", "shop", "friend", "3", "--yes"); err != nil || len(*paid) != 2 || (*paid)[1]["user_id"] != float64(1) {
		t.Fatalf("%v %v", err, *paid)
	}
	if out, _ := runCmd(t, "ldc", "apps"); !strings.Contains(out, "@Neo") {
		t.Errorf("apps: %s", out)
	}
	refused("还不知道「shop」", "friend", "shop", "1", "--yes")
	if err := b.SetOwner("shop", ldc.Contact{UserID: "1", Username: "Neo"}); err != nil {
		t.Fatal(err)
	}
	refused("同一份余额", "shop", "friend", "1", "--yes")
	// a person named like an application is paid only when written with @
	refusedPay := len(*paid)
	if _, err := runCmd(t, "ldc", "pay", "Friend", "1", "--app", "shop", "--yes"); err == nil || !strings.Contains(err.Error(), "transfer") || len(*paid) != refusedPay {
		t.Errorf("paid someone named like an application: %v", err)
	}
	if _, err := runCmd(t, "ldc", "pay", "@friend", "1", "--app", "shop", "--id", "7", "--yes"); err != nil || (*paid)[refusedPay]["user_id"] != float64(7) {
		t.Errorf("@name is the person: %v", err)
	}
	// a new secret does not forget the owner
	if _, err := addApp(t, "good"); err != nil {
		t.Fatal(err)
	}
	if apps, _ := b.Apps(); len(apps) != 2 || apps[1].Owner == nil || apps[1].Owner.UserID != "1" {
		t.Errorf("%+v", apps)
	}
}

func TestLDCPayStopsAtOneInDoubt(t *testing.T) {
	paid := ldcSite(t)
	setLimits(t, "per_command = 5\n")
	b, _ := ldc.Open()
	if err := b.SaveRecord(ldc.Record{No: "n1", ClientID: "app", UserID: "1", Username: "Neo", Amount: 300, State: ldc.StateUnknown}); err != nil {
		t.Fatal(err)
	}
	if _, err := runCmd(t, "ldc", "pay", "neo", "3", "--yes"); err == nil || !strings.Contains(err.Error(), "n1 --resend") || len(*paid) != 0 {
		t.Fatalf("%v, paid %v", err, *paid)
	}
	if out, err := runCmd(t, "ldc", "order", "n1", "--resend", "--yes"); err != nil || len(*paid) != 1 || (*paid)[0]["out_trade_no"] != "n1" {
		t.Fatalf("%v %s %v", err, out, *paid)
	}
}

func TestLDCLink(t *testing.T) {
	ldcSite(t)
	var posted map[string]any
	merchants := `{"currentMerchantId":null,"items":[]}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/session":
			io.WriteString(w, `{"user":{"id":"u","username":"me"},"csrfToken":"c"}`)
		case r.Method == http.MethodGet:
			io.WriteString(w, merchants)
		default:
			_ = json.NewDecoder(r.Body).Decode(&posted)
			io.WriteString(w, `{"merchant":{"id":"m","clientId":"app","credentialVerification":{"status":"checking"}}}`)
		}
	}))
	t.Cleanup(srv.Close)
	s := auth.Session{Cookies: []auth.Cookie{{Name: "hb_session", Value: "x"}}, CSRF: "c", Site: srv.URL}
	old := linkSession
	linkSession = func() (*lafish.Lafish, auth.Session, error) { return &lafish.Lafish{HTTP: httpx.New()}, s, nil }
	t.Cleanup(func() { linkSession = old })

	// the real lafish, and a test Credit
	if _, err := runCmd(t, "ldc", "link", "--yes"); err == nil || !strings.Contains(err.Error(), "一个线上一个测试") {
		t.Fatal(err)
	}
	t.Setenv(lafish.EnvOrigin, srv.URL)
	if out, err := runCmd(t, "ldc", "link", "--yes"); err != nil || posted["secret"] != "good" || posted["mode"] != "real" || strings.Contains(out, "good") {
		t.Fatalf("%v %v %s", err, posted, out)
	}
	merchants = `{"currentMerchantId":"m","items":[{"id":"m","label":"别的","clientId":"other"}]}`
	posted = nil
	if _, err := runCmd(t, "ldc", "link", "--yes"); err == nil || posted != nil {
		t.Fatalf("another merchant is never replaced: %v", err)
	}
	s = auth.Session{Token: "hbp_x", Site: srv.URL}
	if _, err := runCmd(t, "ldc", "link", "--yes"); err == nil || !strings.Contains(err.Error(), "令牌") {
		t.Fatal(err)
	}
}

func TestLDCLookupNeverTrustsATestLafishForTheRealCredit(t *testing.T) {
	t.Setenv("HB_HOME", t.TempDir())
	// canceled, so that nothing is sent even if this computer has a login
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	t.Setenv(ldc.EnvOrigin, "")
	t.Setenv("HB_LAFISH_ORIGIN", "http://127.0.0.1:1")
	if _, err := findPerson(ctx, "neo"); err == nil || !strings.Contains(err.Error(), "测试 lafish") {
		t.Fatal(err)
	}
	// a test Credit may ask the real lafish
	t.Setenv(ldc.EnvOrigin, "http://127.0.0.1:1")
	t.Setenv("HB_LAFISH_ORIGIN", "")
	if _, err := findPerson(ctx, "neo"); err == nil || strings.Contains(err.Error(), "测试 lafish") {
		t.Fatal(err)
	}
}
