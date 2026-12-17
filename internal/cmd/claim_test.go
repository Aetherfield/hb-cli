package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"hb/internal/auth"
	"hb/internal/httpx"
	"hb/internal/provider/lafish"
)

const (
	pktA = "0f9a1c2e-3b4d-4e5f-8a6b-7c8d9e0f1a2b"
	pktB = "1a2b3c4d-5e6f-4a7b-9c8d-0e1f2a3b4c5d"
)

// fakeSite is a lafish API that records what hb sends.
type fakeSite struct {
	activity  map[string]any // GET /activities/:id answers this
	discover  string         // POST /redemptions/discover answers this
	claimCode int
	claimBody string
	discovers []map[string]any
	claims    []map[string]any
	claimPath []string
}

func (f *fakeSite) serve(t *testing.T) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if r.Method == http.MethodPost {
			_ = json.NewDecoder(r.Body).Decode(&body)
		}
		switch {
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/activities/"):
			_ = json.NewEncoder(w).Encode(map[string]any{"activity": f.activity})
		case r.URL.Path == "/api/redemptions/discover":
			f.discovers = append(f.discovers, body)
			w.Write([]byte(f.discover))
		case strings.HasSuffix(r.URL.Path, "/claim"):
			f.claims = append(f.claims, body)
			f.claimPath = append(f.claimPath, r.URL.Path)
			code := f.claimCode
			if code == 0 {
				code = 200
			}
			w.WriteHeader(code)
			w.Write([]byte(f.claimBody))
		case r.URL.Path == "/api/redemptions":
			t.Error("hb must never call POST /redemptions: it claims without the person choosing")
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	old := claimSession
	claimSession = func(context.Context) (lafishSession, error) {
		return lafishSession{
			lf: &lafish.Lafish{API: srv.URL + "/api", HTTP: httpx.New()},
			s:  auth.Session{Token: "hbp_" + strings.Repeat("a", 32)},
		}, nil
	}
	t.Cleanup(func() { claimSession = old })
}

func runCmd(t *testing.T, args ...string) (string, error) {
	t.Helper()
	root := NewRoot()
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs(args)
	err := root.ExecuteContext(context.Background())
	return out.String(), err
}

func activity(mode string) map[string]any {
	return map[string]any{"id": pktA, "title": "测试红包", "status": "active", "participationMode": mode}
}

func TestClaimDirectSubmitsOnce(t *testing.T) {
	f := &fakeSite{activity: activity("direct"), claimBody: `{"result":"claimed","claim":{"amount":"1.20"}}`}
	f.serve(t)
	out, err := runCmd(t, "claim", pktA, "--yes")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if len(f.claims) != 1 || f.claims[0]["participationMode"] != "direct" || f.claims[0]["submissionId"] == nil {
		t.Fatalf("claims=%v", f.claims)
	}
	if _, has := f.claims[0]["password"]; has {
		t.Fatal("a direct claim carries no 口令")
	}
	for _, want := range []string{"测试红包", "点一下就领", "领到了：1.20", "https://hb.lafi.sh/🧧/"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}

func TestClaimWithCodeOnThePacketsPage(t *testing.T) {
	f := &fakeSite{activity: activity("password"), claimBody: `{"result":"incorrect"}`}
	f.serve(t)
	out, err := runCmd(t, "claim", pktA, "--code", "  新年快乐abc  ", "--yes")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	c := f.claims[0]
	if len(f.claims) != 1 || c["password"] != "新年快乐abc" || c["participationMode"] != "password" {
		t.Fatalf("claims=%v", f.claims)
	}
	if _, has := c["discoveryId"]; has {
		t.Fatal("a claim on the packet's page starts a new attempt: no discoveryId")
	}
	if !strings.Contains(out, "口令不对") {
		t.Fatalf("result not shown:\n%s", out)
	}
}

func TestClaimRefusesBeforeSending(t *testing.T) {
	turnstile := activity("direct")
	turnstile["humanCheck"], turnstile["humanCheckMethod"] = true, "turnstile"
	ended := activity("direct")
	ended["status"] = "ended"
	cases := []struct {
		name string
		act  map[string]any
		args []string
		want string
	}{
		{"code judge", activity("code"), nil, "hb play"},
		{"password without code", activity("password"), nil, "--code"},
		{"direct with code", activity("direct"), []string{"--code", "abcdef"}, "去掉 --code"},
		{"ended", ended, nil, "不是进行中"},
		{"turnstile", turnstile, nil, "不替你过"},
		{"bad code", activity("password"), []string{"--code", "ab"}, "6–32"},
		{"code with emoji", activity("password"), []string{"--code", "新年快乐🧧"}, "6–32"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := &fakeSite{activity: c.act}
			f.serve(t)
			_, err := runCmd(t, append([]string{"claim", pktA, "--yes"}, c.args...)...)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err=%v, want %q", err, c.want)
			}
			if len(f.claims) != 0 {
				t.Fatalf("nothing may be sent: %v", f.claims)
			}
		})
	}
}

func TestClaimWithoutATerminalNeedsYes(t *testing.T) {
	f := &fakeSite{activity: activity("direct")}
	f.serve(t)
	if _, err := runCmd(t, "claim", pktA); err == nil || !strings.Contains(err.Error(), "--yes") {
		t.Fatalf("err=%v", err)
	}
	if len(f.claims) != 0 {
		t.Fatal("no confirmation, no claim")
	}
}

func TestClaimErrorsAreNotRetried(t *testing.T) {
	cases := []struct {
		code       int
		body, want string
	}{
		{403, `{"error":{"code":"HUMAN_CHECK_REQUIRED","message":"x"},"humanCheck":{"siteKey":"k","action":"claim","cData":"` + pktA + `"}}`, "Turnstile"},
		{429, `{"error":{"code":"ATTEMPT_COOLDOWN","message":"x"}}`, "冷却"},
		{403, `{"error":{"code":"TOKEN_CLAIMS_OFF","message":"x"}}`, "不允许用个人令牌"},
	}
	for _, c := range cases {
		f := &fakeSite{activity: activity("direct"), claimCode: c.code, claimBody: c.body}
		f.serve(t)
		_, err := runCmd(t, "claim", pktA, "--yes")
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%d: err=%v, want %q", c.code, err, c.want)
		}
		if len(f.claims) != 1 {
			t.Errorf("%d: must not retry: %d claims", c.code, len(f.claims))
		}
	}
}

func discovery(items ...string) string {
	return `{"id":"d0000000-0000-4000-8000-000000000001","claimSubmissionId":"c0000000-0000-4000-8000-000000000002","result":"` +
		map[int]string{0: "none", 1: "single"}[len(items)] + `","items":[` + strings.Join(items, ",") + `],"nextCursor":null}`
}

func item(id, title string, claimed bool) string {
	mine := "null"
	if claimed {
		mine = `{"id":"x"}`
	}
	return `{"id":"` + id + `","title":"` + title + `","status":"active","myClaim":` + mine + `}`
}

func TestRedeemContinuesTheLookup(t *testing.T) {
	f := &fakeSite{discover: discovery(item(pktA, "首页红包", false)), claimBody: `{"result":"claimed","claim":{"amount":"0.50"}}`}
	f.serve(t)
	out, err := runCmd(t, "redeem", "新年快乐abc", "--yes")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if len(f.discovers) != 1 || f.discovers[0]["password"] != "新年快乐abc" || f.discovers[0]["submissionId"] == nil {
		t.Fatalf("discovers=%v", f.discovers)
	}
	if len(f.claims) != 1 || f.claimPath[0] != "/api/activities/"+pktA+"/claim" {
		t.Fatalf("claims=%v at %v", f.claims, f.claimPath)
	}
	c := f.claims[0]
	if c["submissionId"] != "c0000000-0000-4000-8000-000000000002" || c["discoveryId"] != "d0000000-0000-4000-8000-000000000001" ||
		c["password"] != "新年快乐abc" || c["participationMode"] != "password" {
		t.Fatalf("the claim must continue the lookup: %v", c)
	}
	if !strings.Contains(out, "首页红包") || !strings.Contains(out, "领到了：0.50") {
		t.Fatalf("output:\n%s", out)
	}
}

func TestRedeemNothingMatched(t *testing.T) {
	f := &fakeSite{discover: discovery()}
	f.serve(t)
	_, err := runCmd(t, "redeem", "新年快乐abc", "--yes")
	if err == nil || !strings.Contains(err.Error(), "hb claim") {
		t.Fatalf("err=%v", err)
	}
	if len(f.claims) != 0 {
		t.Fatal("nothing matched, nothing claimed")
	}
}

func TestRedeemSeveralNeedsAChoice(t *testing.T) {
	two := strings.Replace(discovery(item(pktA, "一号", false), item(pktB, "二号", false)), `"result":""`, `"result":"multiple"`, 1)
	f := &fakeSite{discover: two, claimBody: `{"result":"claimed"}`}
	f.serve(t)
	if _, err := runCmd(t, "redeem", "新年快乐abc", "--yes"); err == nil || !strings.Contains(err.Error(), "--pick") {
		t.Fatalf("err=%v", err)
	}
	if len(f.claims) != 0 {
		t.Fatal("no choice, no claim")
	}
	if _, err := runCmd(t, "redeem", "新年快乐abc", "--yes", "--pick", "3"); err == nil {
		t.Fatal("--pick out of range")
	}
	if out, err := runCmd(t, "redeem", "新年快乐abc", "--yes", "--pick", "2"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if len(f.claims) != 1 || f.claimPath[0] != "/api/activities/"+pktB+"/claim" {
		t.Fatalf("claims=%v at %v", f.claims, f.claimPath)
	}
}

func TestRedeemSkipsWhatIsAlreadyClaimed(t *testing.T) {
	f := &fakeSite{discover: discovery(item(pktA, "领过的", true))}
	f.serve(t)
	out, err := runCmd(t, "redeem", "新年快乐abc", "--yes")
	if err != nil || !strings.Contains(out, "已经领过") {
		t.Fatalf("err=%v\n%s", err, out)
	}
	if len(f.claims) != 0 {
		t.Fatal("already claimed: nothing sent")
	}
}

func TestRedeemChecksTheCodeFirst(t *testing.T) {
	f := &fakeSite{discover: discovery()}
	f.serve(t)
	for _, bad := range []string{"abc", "has space1", ":red_envelope:", strings.Repeat("口", 33)} {
		if _, err := runCmd(t, "redeem", bad, "--yes"); err == nil {
			t.Errorf("%q should be refused", bad)
		}
	}
	if len(f.discovers) != 0 {
		t.Fatal("a 口令 lafish refuses is never sent")
	}
}

func TestClaimDirectNeedsAPersonalToken(t *testing.T) {
	f := &fakeSite{activity: activity("direct")}
	f.serve(t)
	inner := claimSession
	claimSession = func(ctx context.Context) (lafishSession, error) {
		ls, err := inner(ctx)
		ls.s = auth.Session{CSRF: "c", Cookies: []auth.Cookie{{Name: "hb_session", Value: "v"}}}
		return ls, err
	}
	if _, err := runCmd(t, "claim", pktA, "--yes"); err == nil || !strings.Contains(err.Error(), "--method token") {
		t.Fatalf("err=%v", err)
	}
	if len(f.claims) != 0 {
		t.Fatal("a cookie session must not claim directly")
	}
}
