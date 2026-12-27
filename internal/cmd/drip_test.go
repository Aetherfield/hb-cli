package cmd

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"hb/internal/auth"
	"hb/internal/provider/drip"
)

const (
	dripCookie = "secret-cookie-value"
	openAt     = `"openAt":"2026-12-23T04:30:28.429Z","expiresAt":"2999-01-01T00:00:00Z"`
	openDrips  = `{"code":"chesz3q2","currency":"drip","kind":"lucky","title":"冬至","total":"50.00","count":5,"left":3,` + openAt + `,"over":false,"paused":false,"hasPassword":false,"mine":null,"pay":null,"sender":{"username":"Aether254"},"takers":[{"username":"u1","amount":"1.23","at":"2026-12-23T05:00:00Z"}]}`
)

// dripFake answers as drip.abnt.it does and counts the claims it is sent.
type dripFake struct {
	packet string
	grab   func(w http.ResponseWriter, password string)
	claims int
	t      *testing.T
}

func (f *dripFake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	in := r.Header.Get("Cookie") == "__Host-drip="+dripCookie
	if r.Method != http.MethodGet && r.Header.Get("Origin") != "http://"+r.Host {
		w.WriteHeader(403)
		io.WriteString(w, `{"error":"bad_origin"}`)
		return
	}
	switch r.Method + " " + r.URL.Path {
	case "GET /api/me":
		if !in {
			io.WriteString(w, `{"user":null}`)
			return
		}
		io.WriteString(w, `{"user":{"id":7,"username":"me","name":null},"balance":"12.30","held":"1.00","owed":null}`)
	case "GET /api/square":
		if r.Header.Get("Cookie") != "" {
			f.t.Error("the square is public: the login is not sent")
		}
		if by := r.URL.Query().Get("by"); by != "" {
			fmt.Fprintf(w, `{"items":[{"code":"chesz3q2","currency":"drip","kind":"lucky","title":"by=%s","total":"5.00","count":5,"left":5,"openAt":"2026-12-23T04:30:28.429Z","sender":"s","more":0}]}`, by)
			return
		}
		io.WriteString(w, `{"items":[{"code":"chesz3q2","currency":"ldc","kind":"equal","title":"a\u001b[31mb","total":"5.00","count":5,"left":0,"openAt":"2026-12-23T04:30:28.429Z","sender":"s","more":7}]}`)
	case "GET /api/packets/chesz3q2":
		io.WriteString(w, f.packet)
	case "POST /api/packets/chesz3q2/grab":
		f.claims++
		var b struct {
			Password string `json:"password"`
		}
		_ = json.NewDecoder(r.Body).Decode(&b)
		f.grab(w, b.Password)
	case "GET /api/wallet/ledger":
		io.WriteString(w, `{"items":[{"id":1,"delta":"1.23","after":"12.30","kind":"grab","at":"2026-12-23T05:00:00Z","title":"冬至","code":"chesz3q2","note":null},{"id":2,"delta":"-5.00","after":"11.07","kind":"send","at":"2026-12-23T05:00:00Z","title":null,"code":null,"note":null}]}`)
	default:
		w.WriteHeader(404)
		io.WriteString(w, `{"error":"missing"}`)
	}
}

func startDrip(t *testing.T, f *dripFake, login bool) {
	t.Helper()
	t.Setenv("HB_HOME", t.TempDir())
	f.t = t
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	d, err := dripSite()
	if err != nil {
		t.Fatal(err)
	}
	old := d.BaseURL
	d.BaseURL = srv.URL
	t.Cleanup(func() { d.BaseURL = old })
	_ = auth.Delete("default", "drip")
	if login {
		if err := auth.Save("default", auth.Session{Provider: "drip", Cookies: []auth.Cookie{{Name: "__Host-drip", Value: dripCookie}}}); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = auth.Delete("default", "drip") })
	}
}

func runHB(args ...string) (string, error) {
	root := NewRoot()
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs(append(args, "--profile", "default"))
	err := root.Execute()
	return out.String(), err
}

func TestDripIsReadWithoutALogin(t *testing.T) {
	startDrip(t, &dripFake{packet: openDrips}, false)
	out, err := runHB("drip", "square")
	if err != nil || !strings.Contains(out, "抢完了（5 份）") || !strings.Contains(out, "5.00 LDC · 均分") || strings.Contains(out, "\x1b") {
		t.Errorf("square: %v\n%q", err, out)
	}
	out, err = runHB("drip", "show", "https://drip.abnt.it/r/chesz3q2")
	if err != nil || !strings.Contains(out, "剩 3/5 份") || !strings.Contains(out, "u1 1.23") {
		t.Errorf("show: %v\n%s", err, out)
	}
	if _, err = runHB("drip", "balance"); err == nil || !strings.Contains(err.Error(), "hb login drip") {
		t.Errorf("balance without a login: %v", err)
	}
	if _, err = runHB("drip", "claim", "chesz3q2", "--yes"); err == nil || !strings.Contains(err.Error(), "hb login drip") {
		t.Errorf("claim without a login: %v", err)
	}
}

func TestDripSquareOfOneSender(t *testing.T) {
	startDrip(t, &dripFake{}, false)
	if out, err := runHB("drip", "square"); err != nil || !strings.Contains(out, "还有 7 个能领的：hb drip square --by s") {
		t.Errorf("more: %v\n%s", err, out)
	}
	if out, err := runHB("drip", "square", "--by", "@a&b"); err != nil || !strings.Contains(out, "by=a&b") || strings.Contains(out, "--by") {
		t.Errorf("--by: %v\n%s", err, out)
	}
	if _, err := runHB("drip", "square", "--by", " "); err == nil {
		t.Error("an empty --by must not list everybody")
	}
}

func TestDripTitlesAndContests(t *testing.T) {
	startDrip(t, &dripFake{packet: strings.Replace(openDrips, `"takers"`, `"luckiest":{"username":"a","amount":"9.00","ms":10},"fastest":{"username":"b","amount":"1.00","ms":1234},"unluckiest":null,"slowest":null,"twins":["c","d"],"takers"`, 1)}, false)
	out, err := runHB("drip", "show", "chesz3q2")
	if err != nil || !strings.Contains(out, "手气王 a 9.00") || !strings.Contains(out, "手速王 b 开抢后 1.234s") || !strings.Contains(out, "金额一样 c 和 d") || strings.Contains(out, "亡") {
		t.Errorf("titles: %v\n%s", err, out)
	}
	startDrip(t, &dripFake{packet: strings.Replace(openDrips, `"lucky"`, `"code"`, 1)}, false)
	out, err = runHB("drip", "show", "chesz3q2")
	if err != nil || !strings.Contains(out, "比代码 · 前 5 名分") || strings.Contains(out, "剩") {
		t.Errorf("contest: %v\n%s", err, out)
	}
}

func TestDripPacketsInPointsAndRiddles(t *testing.T) {
	points := strings.Replace(openDrips, `"currency":"drip"`, `"currency":"points","points":{"name":"某站","unit":"瓜子","step":100,"host":"p.example"}`, 1)
	f := &dripFake{packet: points, grab: func(w http.ResponseWriter, _ string) { io.WriteString(w, `{"amount":"3","left":2,"pay":"done"}`) }}
	startDrip(t, f, true)
	out, err := runHB("drip", "claim", "chesz3q2", "--yes")
	if err != nil || !strings.Contains(out, "领到了 3 瓜子") || !strings.Contains(out, "某站（p.example）的账号") || strings.Contains(out, "雨额") || strings.Contains(out, "Credit") {
		t.Errorf("points: %v\n%s", err, out)
	}
	for in, want := range map[[2]string]string{{"drip", ""}: "雨额", {"ldc", ""}: "LDC", {"points", "瓜子"}: "瓜子", {"points", ""}: "三方积分", {"new", ""}: "new"} {
		if got := dripUnit(in[0], in[1]); got != want {
			t.Errorf("dripUnit(%q) = %q, want %q", in, got, want)
		}
	}
	var b bytes.Buffer
	if err := writeDripCards(&b, []drip.Card{{Code: "2026", Currency: "points", Unit: "瓜子", Kind: "riddle", Title: "猜数", Total: "50", Count: 1, Left: 1, Pool: "20"}}, ""); err != nil || !strings.Contains(b.String(), "50 瓜子 · 判定器") || !strings.Contains(b.String(), "奖池剩 20") {
		t.Errorf("riddle: %v\n%s", err, b.String())
	}
}

func TestDripBalanceAndRecords(t *testing.T) {
	startDrip(t, &dripFake{}, true)
	out, err := runHB("drip", "balance")
	if err != nil || !strings.Contains(out, "12.30 雨额") || !strings.Contains(out, "1.00 因为别人的争议冻结") {
		t.Errorf("balance: %v\n%s", err, out)
	}
	out, err = runHB("drip", "records")
	if err != nil || !strings.Contains(out, "抢到 +1.23") || !strings.Contains(out, "发红包 -5.00") {
		t.Errorf("records: %v\n%s", err, out)
	}
	out, err = runHB("drip", "balance", "--json")
	if err != nil || strings.Contains(out, dripCookie) || !json.Valid([]byte(out)) {
		t.Errorf("json: %v\n%s", err, out)
	}
}

func TestDripClaimIsSentOnce(t *testing.T) {
	ok := func(w http.ResponseWriter, _ string) {
		io.WriteString(w, `{"amount":"1.23","balance":"13.53","left":2}`)
	}
	for _, args := range [][]string{{"drip", "claim", "chesz3q2", "--yes"}, {"claim", "https://drip.abnt.it/r/chesz3q2", "--yes"}} {
		f := &dripFake{packet: openDrips, grab: ok}
		startDrip(t, f, true)
		out, err := runHB(args...)
		if err != nil || f.claims != 1 || !strings.Contains(out, "领到了 1.23 雨额") {
			t.Errorf("%v: %v, %d claims\n%s", args, err, f.claims, out)
		}
	}
	// Not a terminal and no --yes: nothing is sent.
	f := &dripFake{packet: openDrips, grab: ok}
	startDrip(t, f, true)
	if _, err := runHB("drip", "claim", "chesz3q2"); err == nil || f.claims != 0 {
		t.Errorf("without --yes: %v, %d claims", err, f.claims)
	}
	// With --json, stdout is the result alone.
	out, err := runHB("drip", "claim", "chesz3q2", "--yes", "--json")
	if err != nil || !json.Valid([]byte(out)) {
		t.Errorf("json claim: %v\n%s", err, out)
	}
}

func TestDripRefusalsAndUnclearAnswers(t *testing.T) {
	answer := func(status int, body string) func(http.ResponseWriter, string) {
		return func(w http.ResponseWriter, _ string) { w.WriteHeader(status); io.WriteString(w, body) }
	}
	for name, c := range map[string]struct {
		grab func(http.ResponseWriter, string)
		want string
		not  string
	}{
		"refused":  {answer(409, `{"error":"gone"}`), "抢完了", "不要直接再领"},
		"server":   {answer(500, `{"error":"server"}`), "不要直接再领", ""},
		"not json": {answer(200, `<html>`), "不要直接再领", ""},
		"dropped": {func(w http.ResponseWriter, _ string) {
			c, _, _ := w.(http.Hijacker).Hijack()
			c.Close()
		}, "不要直接再领", ""},
	} {
		f := &dripFake{packet: openDrips, grab: c.grab}
		startDrip(t, f, true)
		_, err := runHB("drip", "claim", "chesz3q2", "--yes")
		if err == nil || !strings.Contains(err.Error(), c.want) || (c.not != "" && strings.Contains(err.Error(), c.not)) || f.claims != 1 {
			t.Errorf("%s: %v, %d claims", name, err, f.claims)
		}
	}
}

func TestDripClaimsThatCannotWorkAreNotSent(t *testing.T) {
	edit := func(old, new string) string {
		if !strings.Contains(openDrips, old) {
			t.Fatalf("no %q in the sample", old)
		}
		return strings.Replace(openDrips, old, new, 1)
	}
	for name, c := range map[string]struct {
		packet string
		args   []string
		want   string
	}{
		"contest":    {edit(`"lucky"`, `"code"`), nil, "比代码"},
		"riddle":     {edit(`"lucky"`, `"riddle"`), nil, "判定器"},
		"own points": {strings.Replace(edit(`"currency":"drip"`, `"currency":"points"`), `"over"`, `"isSender":true,"over"`, 1), nil, "自己发的"},
		"taken":      {edit(`"mine":null`, `"mine":"2.00"`), nil, "已经领过"},
		"gone":       {edit(`"left":3`, `"left":0`), nil, "抢完了"},
		"over":       {edit(`"over":false`, `"over":true`), nil, "已经结束"},
		"paused":     {edit(`"paused":false`, `"paused":true`), nil, "暂停"},
		"early":      {edit(`"openAt":"2026`, `"openAt":"2998`), nil, "开抢时间"},
		"needs code": {edit(`"hasPassword":false`, `"hasPassword":true`), nil, "--code"},
		"extra code": {openDrips, []string{"--code", "小龙虾小龙虾"}, "去掉 --code"},
		"empty code": {openDrips, []string{"--code", " "}, "空的"},
		"own in LDC": {strings.Replace(edit(`"currency":"drip"`, `"currency":"ldc"`), `"over"`, `"isSender":true,"over"`, 1), nil, "自己发的"},
	} {
		f := &dripFake{packet: c.packet, grab: func(http.ResponseWriter, string) {}}
		startDrip(t, f, true)
		_, err := runHB(append([]string{"drip", "claim", "chesz3q2", "--yes"}, c.args...)...)
		if err == nil || !strings.Contains(err.Error(), c.want) || f.claims != 0 {
			t.Errorf("%s: %v, %d claims", name, err, f.claims)
		}
	}
}

func TestDripPasscodeGoesInTheBody(t *testing.T) {
	var got string
	f := &dripFake{packet: strings.Replace(openDrips, `"hasPassword":false`, `"hasPassword":true`, 1),
		grab: func(w http.ResponseWriter, pw string) {
			got = pw
			w.WriteHeader(409)
			io.WriteString(w, `{"error":"password"}`)
		}}
	startDrip(t, f, true)
	if _, err := runHB("drip", "claim", "chesz3q2", "--yes", "--code", " 小龙虾小龙虾 "); err == nil || !strings.Contains(err.Error(), "口令不对") || got != "小龙虾小龙虾" || f.claims != 1 {
		t.Errorf("%v, sent %q, %d claims", err, got, f.claims)
	}
}

func TestDripRefs(t *testing.T) {
	for s, want := range map[string]string{
		"https://drip.abnt.it/r/chesz3q2": "chesz3q2", "https://drip.abnt.it/r/chesz3q2/?x=1": "chesz3q2", " chesz3q2 ": "chesz3q2",
		"https://evil.example/r/chesz3q2": "", "https://drip.abnt.it.evil.example/r/chesz3q2": "", "https://drip.abnt.it/r/../api/me": "", "abc": "", "abcdefghijklmnopq": "", "Abcd": "",
		"https://drip.abnt.it/r/2026": "2026", "happynewyear2027": "happynewyear2027", // chosen by the sender
	} {
		if got, err := drip.ParseRef(s); got != want || (err == nil) != (want != "") {
			t.Errorf("ParseRef(%q) = %q, %v", s, got, err)
		}
	}
	for s, want := range map[string]int64{
		"123": 123, "https://linux.do/t/topic/123": 123, "https://linux.do/t/topic/123/45?u=a": 123, "https://linux.do/t/123": 123,
		"https://linux.do/u/123": 0, "https://evil.example/t/topic/123": 0, "-1": 0, "0": 0,
	} {
		if got, err := drip.ParseTopic(s); got != want || (err == nil) != (want != 0) {
			t.Errorf("ParseTopic(%q) = %d, %v", s, got, err)
		}
	}
}

func TestDripHasNoExtensionLogin(t *testing.T) {
	t.Setenv("HB_HOME", t.TempDir())
	if _, err := runHB("login", "drip", "--method", "ext"); err == nil || !strings.Contains(err.Error(), "clean") {
		t.Errorf("%v", err)
	}
}
