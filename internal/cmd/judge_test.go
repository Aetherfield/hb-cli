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

	"hb/internal/auth"
	"hb/internal/httpx"
	"hb/internal/provider/lafish"
)

const judgeA = "7c8d9e0f-1a2b-4c3d-8e4f-5a6b7c8d9e0f"

// fakeJudges answers the paths given ("METHOD /path") and keeps what was sent.
type fakeJudges struct {
	answers map[string]string // "409 {...}" for another status than 200
	sent    map[string]map[string]any
	calls   []string
}

func (f *fakeJudges) serve(t *testing.T, s auth.Session) {
	t.Helper()
	f.sent = map[string]map[string]any{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := r.Method + " " + strings.TrimPrefix(r.URL.Path, "/api")
		f.calls = append(f.calls, key)
		if r.Method != http.MethodGet {
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			f.sent[key] = body
		}
		answer, ok := f.answers[key]
		if !ok {
			answer = `404 {"error":{"code":"JUDGE_NOT_FOUND","message":"未找到判定器"}}`
		}
		status := 200
		if answer[0] != '{' {
			fmt.Sscanf(answer, "%d", &status)
			answer = answer[4:]
		}
		w.WriteHeader(status)
		io.WriteString(w, answer)
	}))
	t.Cleanup(srv.Close)
	old := claimSession
	claimSession = func(context.Context) (lafishSession, error) {
		return lafishSession{lf: &lafish.Lafish{API: srv.URL + "/api", HTTP: httpx.New()}, s: s}, nil
	}
	t.Cleanup(func() { claimSession = old; flagJSON = false })
}

var (
	byToken  = auth.Session{Token: "hbp_" + strings.Repeat("a", 32)}
	byCookie = auth.Session{Cookies: []auth.Cookie{{Name: "s", Value: "v"}}, CSRF: "c"}
)

func (f *fakeJudges) wrote() bool {
	for _, c := range f.calls {
		if !strings.HasPrefix(c, "GET ") {
			return true
		}
	}
	return false
}

func newWorkspace(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "猜口令")
	if _, err := runCmd(t, "judge", "init", dir); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestJudgeInitOverwritesNothing(t *testing.T) {
	dir := newWorkspace(t)
	m, err := readManifest(dir)
	if err != nil || m.Name != "猜口令" || m.ID != "" {
		t.Fatalf("%+v %v", m, err)
	}
	js := filepath.Join(dir, "judge.js")
	if err := os.WriteFile(js, []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := runCmd(t, "judge", "init", dir); err == nil {
		t.Fatal("it wrote over a file")
	}
	if b, _ := os.ReadFile(js); string(b) != "mine" {
		t.Fatalf("judge.js is now %q", b)
	}
}

func TestJudgeDeployMakesOneAndRemembersIt(t *testing.T) {
	passed := `{"check":{"passed":true,"deploysLeft":4,"tests":[{"name":"一","passed":true}],"judge":{"id":"` + judgeA + `","name":"猜口令","version":1}}}`
	f := &fakeJudges{answers: map[string]string{"POST /judge/check": passed}}
	f.serve(t, byToken)
	dir := newWorkspace(t)
	if out, err := runCmd(t, "judge", "deploy", dir); err != nil || !strings.Contains(out, "第 1 版") {
		t.Fatalf("%v\n%s", err, out)
	}
	// nothing that publishes: a new one is made with the site's defaults
	target := f.sent["POST /judge/check"]["judge"].(map[string]any)
	if len(target) != 1 || target["name"] != "猜口令" {
		t.Fatalf("sent %v", target)
	}
	if m, _ := readManifest(dir); m.ID != judgeA {
		t.Fatalf("judge.json has %+v", m)
	}

	// the next deploy goes into it; in the 广场 it asks first
	mine := "GET /me/judges/" + judgeA
	f.answers[mine] = `{"judge":{"id":"` + judgeA + `","name":"猜口令","listed":true}}`
	f.calls = nil
	if _, err := runCmd(t, "judge", "deploy", dir); err == nil || f.wrote() {
		t.Fatalf("deployed a listed one unasked: %v %v", err, f.calls)
	}
	if _, err := runCmd(t, "judge", "deploy", dir, "--yes"); err != nil {
		t.Fatal(err)
	}
	target = f.sent["POST /judge/check"]["judge"].(map[string]any)
	if len(target) != 1 || target["id"] != judgeA {
		t.Fatalf("sent %v", target)
	}
}

func TestJudgeDeployWithoutAnAnswerWarnsOfASecond(t *testing.T) {
	f := &fakeJudges{answers: map[string]string{"POST /judge/check": `502 {}`}}
	f.serve(t, byToken)
	if _, err := runCmd(t, "judge", "deploy", newWorkspace(t)); err == nil || !strings.Contains(err.Error(), "hb judge mine") {
		t.Fatal(err)
	}
	// and once only
	if len(f.calls) != 1 {
		t.Fatalf("sent %v", f.calls)
	}
}

func TestJudgeLimitIsSaidInTheSitesWords(t *testing.T) {
	f := &fakeJudges{answers: map[string]string{"POST /judge/check": `429 {"error":{"code":"JUDGE_DEPLOY_LIMIT","message":"今天的 5 次部署用完了，明天再来。"}}`}}
	f.serve(t, byToken)
	if _, err := runCmd(t, "judge", "check", newWorkspace(t)); err == nil || err.Error() != "今天的 5 次部署用完了，明天再来。" {
		t.Fatal(err)
	}
}

func TestJudgeCheckThatFailsIsAnError(t *testing.T) {
	f := &fakeJudges{answers: map[string]string{"POST /judge/check": `{"check":{"passed":false,"tests":[{"name":"一\u001b[2J","passed":false,"problem":"message 不一样"}]}}`}}
	f.serve(t, byToken)
	out, err := runCmd(t, "judge", "check", newWorkspace(t))
	if err == nil || !strings.Contains(out, "message 不一样") || strings.Contains(out, "\x1b") {
		t.Fatalf("%v\n%q", err, out)
	}
	if _, ok := f.sent["POST /judge/check"]["judge"]; ok {
		t.Fatal("a check must not name a 判定器")
	}
}

func TestJudgePullOfSomeoneElsesIsACopy(t *testing.T) {
	f := &fakeJudges{answers: map[string]string{
		"GET /judges/" + judgeA: `{"judge":{"id":"` + judgeA + `","name":"别人的","version":{"n":3,"code":"export function judge() {}"}}}`,
	}}
	f.serve(t, byToken)
	dir := filepath.Join(t.TempDir(), "copy")
	if out, err := runCmd(t, "judge", "pull", lafish.Origin()+"/judges/"+judgeA, "--dir", dir); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if m, _ := readManifest(dir); m.ID != "" || m.BasedOn != judgeA {
		t.Fatalf("judge.json has %+v", m)
	}
	// a second pull leaves what was edited
	if _, err := runCmd(t, "judge", "pull", judgeA, "--dir", dir); err == nil {
		t.Fatal("it wrote over the files")
	}
	f.answers["GET /judges/"+judgeA] = `{"judge":{"name":"别人的","version":{"n":3,"code":null}}}`
	if _, err := runCmd(t, "judge", "pull", judgeA, "--dir", filepath.Join(dir, "x")); err == nil || !strings.Contains(err.Error(), "没有公开") {
		t.Fatal(err)
	}
	for _, bad := range []string{"../../etc", "https://example.com/judges/" + judgeA, ""} {
		if _, err := runCmd(t, "judge", "pull", bad); err == nil {
			t.Errorf("took %q", bad)
		}
	}
}

func TestJudgePublishingWantsTheCookieAndAYes(t *testing.T) {
	mine := `{"judge":{"id":"` + judgeA + `","name":"我的","listed":false,"featurable":true,"notice":{"text":"旧公告"}}}`
	f := &fakeJudges{answers: map[string]string{"GET /me/judges/" + judgeA: mine}}
	f.serve(t, byToken)
	for _, args := range [][]string{{"listing", judgeA, "--listed", "--yes"}, {"notice", judgeA, "--outdated"}} {
		if _, err := runCmd(t, append([]string{"judge"}, args...)...); err == nil || !strings.Contains(err.Error(), "个人令牌") {
			t.Errorf("%v: %v", args, err)
		}
	}
	if len(f.calls) != 0 {
		t.Fatalf("sent %v", f.calls)
	}

	listing, notice := "PUT /me/judges/"+judgeA+"/listing", "PUT /me/judges/"+judgeA+"/notice"
	f = &fakeJudges{answers: map[string]string{"GET /me/judges/" + judgeA: mine, listing: mine, notice: mine}}
	f.serve(t, byCookie)
	for _, args := range [][]string{{"listing", judgeA}, {"notice", judgeA}, {"listing", judgeA, "--listed"}} {
		if _, err := runCmd(t, append([]string{"judge"}, args...)...); err == nil || f.wrote() {
			t.Errorf("%v: %v, sent %v", args, err, f.calls)
		}
	}
	if _, err := runCmd(t, "judge", "listing", judgeA, "--listed", "--yes"); err != nil {
		t.Fatal(err)
	}
	if b := f.sent[listing]; b["listed"] != true || b["featurable"] != true {
		t.Errorf("listing sent %v", b)
	}
	// what was not named stays
	if _, err := runCmd(t, "judge", "notice", judgeA, "--outdated"); err != nil {
		t.Fatal(err)
	}
	if b := f.sent[notice]; b["notice"] != "旧公告" || b["outdated"] != true {
		t.Errorf("notice sent %v", b)
	}
}

func TestJudgeOnASiteWhoseTokensCannotWriteYet(t *testing.T) {
	f := &fakeJudges{answers: map[string]string{"GET /me/judges": `401 {"error":{"code":"AUTHENTICATION_REQUIRED","message":"请先登录"}}`}}
	f.serve(t, byToken)
	if _, err := runCmd(t, "judge", "mine"); err == nil || !strings.Contains(err.Error(), "cookie") {
		t.Fatal(err)
	}
}
