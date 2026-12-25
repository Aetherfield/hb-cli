package cmd

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"hb/internal/auth"
	"hb/internal/provider/drip"
)

var dripToken = "drip_pat_" + strings.Repeat("0a", 32)

const dripLimits = "[send.drip]\nbatch = 100\ndaily = 100\n[send.ldc]\nbatch = 100\ndaily = 100\n"

// dripSendFake makes packets as Drip does: one for each request ID, and the
// same one again for the same ID.
type dripSendFake struct {
	t      *testing.T
	me     string
	made   map[string]string // request ID -> what was sent
	codes  map[string]string
	order  []map[string]any
	asked  int
	before func(n int, w http.ResponseWriter) bool // answers instead, nothing made
	after  func(n int, w http.ResponseWriter) bool // answers instead, though it was made
}

const dripRich = `{"user":{"id":7,"username":"me"},"balance":"50.00","held":null,"owed":null,"banned":null,"token":{"name":"hb","send":true,"limit":"80.00","sentToday":"0.00"}}`

func (f *dripSendFake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.Method + " " + r.URL.Path {
	case "GET /api/me":
		io.WriteString(w, f.me)
	case "POST /api/packets":
		f.asked++
		var b map[string]any
		_ = json.NewDecoder(r.Body).Decode(&b)
		if f.before != nil && f.before(f.asked, w) {
			return
		}
		id, _ := b["requestId"].(string)
		raw, _ := json.Marshal(b)
		code := f.codes[id]
		if code == "" {
			code = fmt.Sprintf("packet%02d", len(f.made))
			f.made[id], f.codes[id] = string(raw), code
			f.order = append(f.order, b)
		} else if f.made[id] != string(raw) {
			f.t.Errorf("the same request with other contents:\n%s\n%s", f.made[id], raw)
		}
		if f.after != nil && f.after(f.asked, w) {
			return
		}
		fmt.Fprintf(w, `{"code":%q,"again":false}`, code)
	default:
		f.t.Errorf("%s %s", r.Method, r.URL.Path)
	}
}

func startDripSend(t *testing.T, s auth.Session) *dripSendFake {
	t.Helper()
	t.Setenv("HB_HOME", t.TempDir())
	f := &dripSendFake{t: t, me: dripRich, made: map[string]string{}, codes: map[string]string{}}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	useDrip(t, srv.URL)
	s.Provider = "drip"
	if err := auth.Save("default", s); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = auth.Delete("default", "drip") })
	sendLimits(t, dripLimits)
	return f
}

// useDrip points hb at another Drip, and leaves out the waiting.
func useDrip(t *testing.T, url string) *drip.Drip {
	d, err := dripSite()
	if err != nil {
		t.Fatal(err)
	}
	old, wait, again := d.BaseURL, dripPause, dripAgain
	d.BaseURL, dripPause, dripAgain = url, 0, 0
	t.Cleanup(func() { d.BaseURL, dripPause, dripAgain = old, wait, again })
	return d
}

func dripBatch(t *testing.T) *sendBatch {
	t.Helper()
	origin, _ := dripOrigin()
	all, err := batchesOf(origin)
	if err != nil || len(all) == 0 {
		t.Fatal(all, err)
	}
	return all[0]
}

func TestDripSendOneAndMany(t *testing.T) {
	f := startDripSend(t, auth.Session{Token: dripToken})
	refused := func(want string, args ...string) {
		t.Helper()
		if out, err := runHB(append([]string{"drip", "send"}, args...)...); err == nil || !strings.Contains(err.Error(), want) || f.asked != 0 {
			t.Errorf("%v: %v, asked %d\n%s", args, err, f.asked, out)
		}
	}
	one := []string{"--title", "晚上好", "--amount", "10", "--count", "20"}
	with := func(more ...string) []string { return append(append([]string{}, one...), more...) }
	refused("至少写上")
	refused("要你确认", one...)
	refused("Drip 没有", with("--yes", "--set", "附带网页=https://a.example")...)
	refused("只能写", with("--yes", "--source", "🐟")...)
	refused("令牌只能发雨额", with("--yes", "--source", "LDC")...)
	file := table(t, "标题,总额,份数,口令,最低等级\n一,10,20,,\n二,5,10,恭喜发财大吉大利,2\n")
	refused("第 3 行", "--file", table(t, "标题,总额,份数\n一,10,20\n二,x,10\n"), "--yes")

	sendLimits(t, "[send.\"💧\"]\nbatch = 14\ndaily = 100\n")
	refused("一次上限 14.00", "--file", file, "--yes")
	sendLimits(t, "")
	refused("设上限", with("--yes")...)
	sendLimits(t, dripLimits)
	for me, want := range map[string]string{
		strings.Replace(dripRich, `"50.00"`, `"9.99"`, 1):                                                      "雨额不够",
		strings.Replace(dripRich, `"held":null`, `"held":"45.00"`, 1):                                          "可用 5.00",
		strings.Replace(dripRich, `"owed":null`, `"owed":"1.00"`, 1):                                           "还清前",
		strings.Replace(dripRich, `"banned":null`, `"banned":{"reason":"x"}`, 1):                               "被封",
		strings.Replace(dripRich, `"sentToday":"0.00"`, `"sentToday":"75.00"`, 1):                              "每日上限",
		strings.Replace(dripRich, `"send":true,"limit":"80.00"`, `"send":false,"limit":null`, 1):               "不能发红包",
		strings.Replace(strings.Replace(dripRich, "50.00", "0.00", 1), `"limit":"80.00"`, `"limit":"1.00"`, 1): "雨额不够",
	} {
		f.me = me
		refused(want, with("--yes")...)
	}
	f.me = dripRich

	out, err := runHB("drip", "send", "--file", file, "--check")
	if err != nil || f.asked != 0 || !strings.Contains(out, "什么都没有发") || !strings.Contains(out, "合计 15.00 雨额") {
		t.Errorf("--check: %v, asked %d\n%s", err, f.asked, out)
	}
	out, err = runHB("drip", "send", "--file", file, "--yes")
	if err != nil || f.asked != 2 || !strings.Contains(out, "https://drip.abnt.it/r/packet01") || !strings.Contains(out, "发了 2") {
		t.Fatalf("%v, asked %d\n%s", err, f.asked, out)
	}
	if a, b := f.order[0], f.order[1]; a["total"] != "10.00" || a["count"] != 20.0 || a["passwords"] != nil || b["minLevel"] != 2.0 || fmt.Sprint(b["passwords"]) != "[恭喜发财大吉大利]" {
		t.Errorf("%v\n%v", a, b)
	}
	b := dripBatch(t)
	raw, _ := json.Marshal(b)
	if strings.Contains(string(raw), "恭喜") || strings.Contains(string(raw), dripToken) {
		t.Errorf("a secret in the batch: %s", raw)
	}
	// hb send does not mix them up with lafish's
	if all, err := batches(); err != nil || len(all) != 0 {
		t.Error(all, err)
	}

	out, err = runHB("drip", "send", "status")
	if err != nil || !strings.Contains(out, b.ID) {
		t.Errorf("%v\n%s", err, out)
	}
	for as, want := range map[string]string{
		"网页":  "https://drip.abnt.it/r/packet00\nhttps://drip.abnt.it/r/packet01\n",
		"帖子":  "- [一](https://drip.abnt.it/r/packet00)\n",
		"csv": "二,5.00,雨额,10,https://drip.abnt.it/r/packet01",
	} {
		if out, err := runHB("drip", "send", "export", b.ID, "--as", as); err != nil || !strings.Contains(out, want) {
			t.Errorf("%s: %v\n%s", as, err, out)
		}
	}
	if out, err := runHB("drip", "send", "export", b.ID, "--only", "2"); err != nil || out != "https://drip.abnt.it/r/packet01\n" {
		t.Errorf("%v\n%s", err, out)
	}
	if out, err := runHB("drip", "send", "resume", b.ID, "--yes"); err != nil || f.asked != 2 || !strings.Contains(out, "已经发完了") {
		t.Errorf("%v\n%s", err, out)
	}
}

// However an answer is lost, each packet is made once.
func TestDripSendIsNeverTwice(t *testing.T) {
	drop := func(w http.ResponseWriter) bool {
		c, _, _ := w.(http.Hijacker).Hijack()
		c.Close()
		return true
	}
	file := table(t, "标题,总额,份数\n一,10,20\n二,5,10\n三,5,10\n")
	send := []string{"drip", "send", "--file", file, "--yes"}

	// lost once: asked again with the same ID, within the same run
	f := startDripSend(t, auth.Session{Token: dripToken})
	f.after = func(n int, w http.ResponseWriter) bool { return n == 2 && drop(w) }
	if out, err := runHB(send...); err != nil || len(f.made) != 3 || f.asked != 4 {
		t.Errorf("%v, made %d, asked %d\n%s", err, len(f.made), f.asked, out)
	}

	// lost for good: stops, and is taken up again
	f = startDripSend(t, auth.Session{Token: dripToken})
	f.after = func(n int, w http.ResponseWriter) bool {
		if n < 2 {
			return false
		}
		if n%2 == 0 {
			return drop(w)
		}
		w.WriteHeader(500)
		io.WriteString(w, `{"error":"server"}`)
		return true
	}
	out, err := runHB(send...)
	b := dripBatch(t)
	if err == nil || !strings.Contains(err.Error(), "「二」不知道发了没有") || len(f.made) != 2 || !strings.Contains(out, "resume "+b.ID) || b.Rows[1].State != sendOpening || b.Rows[2].State != sendPlanned {
		t.Fatalf("%v, made %d\n%s", err, len(f.made), out)
	}
	// a refusal that says nothing of the earlier request leaves it in doubt
	f.after = nil
	f.before = func(_ int, w http.ResponseWriter) bool {
		w.WriteHeader(401)
		io.WriteString(w, `{"error":"token_invalid"}`)
		return true
	}
	if _, err := runHB("drip", "send", "resume", b.ID, "--yes"); err == nil || dripBatch(t).Rows[1].State != sendOpening {
		t.Errorf("%v, %+v", err, dripBatch(t).Rows[1])
	}
	f.before = nil
	// other contents are not sent under the old ID
	asked := f.asked
	if _, err := runHB("drip", "send", "resume", b.ID, "--yes", "--set", "广场=是"); err == nil || !strings.Contains(err.Error(), "不一样") || f.asked != asked {
		t.Errorf("%v", err)
	}
	if out, err := runHB("drip", "send", "resume", b.ID, "--yes"); err != nil || len(f.made) != 3 || dripBatch(t).count(sendOpen) != 3 {
		t.Errorf("%v, made %d\n%s", err, len(f.made), out)
	}
}

func TestDripSendRefusals(t *testing.T) {
	file := table(t, "标题,总额,份数\n一,10,20\n二,5,10\n三,5,10\n")
	refuse := func(at int, status int, code string) func(int, http.ResponseWriter) bool {
		return func(n int, w http.ResponseWriter) bool {
			if n != at {
				return false
			}
			w.WriteHeader(status)
			fmt.Fprintf(w, `{"error":%q}`, code)
			return true
		}
	}
	// what is wrong with one packet does not hold the others back
	f := startDripSend(t, auth.Session{Token: dripToken})
	f.before = refuse(2, 409, "check_off")
	out, err := runHB("drip", "send", "--file", file, "--yes")
	if err == nil || !strings.Contains(err.Error(), "有 1 个 Drip 没收") || len(f.made) != 2 || !strings.Contains(out, "第 3 行「二」Drip 不收") || strings.Contains(out, "resume") {
		t.Errorf("%v, made %d\n%s", err, len(f.made), out)
	}
	// what is wrong with the account stops it, and nothing is in doubt
	f = startDripSend(t, auth.Session{Token: dripToken})
	f.before = refuse(2, 409, "balance")
	out, err = runHB("drip", "send", "--file", file, "--yes")
	if b := dripBatch(t); err == nil || !strings.Contains(err.Error(), "雨额不够") || len(f.made) != 1 || b.count(sendPlanned) != 2 || !strings.Contains(out, "resume") {
		t.Errorf("%v, made %d\n%s", err, len(f.made), out)
	}
	// with a cookie LDC may be sent, which takes no 雨额
	f = startDripSend(t, auth.Session{Cookies: []auth.Cookie{{Name: "__Host-drip", Value: dripCookie}}})
	f.me = `{"user":{"id":7,"username":"me"},"balance":"0.00","held":null,"owed":null,"banned":null}`
	out, err = runHB("drip", "send", "--file", file, "--source", "LDC", "--yes")
	if err != nil || len(f.made) != 3 || f.order[0]["currency"] != "ldc" || !strings.Contains(out, "合计 20.00 LDC") {
		t.Errorf("%v, made %d\n%s", err, len(f.made), out)
	}
}

func TestDripTokenClaims(t *testing.T) {
	asks := strings.Replace(openDrips, `"over":false`, `"over":false,"tokensOk":true,"checks":["cap"]`, 1)
	f := &dripFake{packet: asks}
	startDrip(t, f, true)
	if _, err := runHB("drip", "claim", "chesz3q2", "--yes"); err == nil || !strings.Contains(err.Error(), "人机验证") || f.claims != 0 {
		t.Errorf("a cookie: %v, %d claims", err, f.claims)
	}
	p := drip.Packet{Left: 1, Checks: []string{"cap"}}
	if err := dripClaimable(p, false, true, p.OpenAt); err != nil {
		t.Errorf("a token is not asked: %v", err)
	}
	no := false
	p.TokensOk = &no
	if err := dripClaimable(p, false, true, p.OpenAt); err == nil {
		t.Error("the sender takes no tokens")
	}
}

// TestDripSendOnARealDrip runs against a Drip of your own, never the real
// site: HB_DRIP_DEV is its address on this computer, HB_DRIP_DEV_TOKEN a token
// that may send at least 100, HB_DRIP_DEV_COOKIE a login's cookie.
func TestDripSendOnARealDrip(t *testing.T) {
	site, token, cookie := os.Getenv("HB_DRIP_DEV"), os.Getenv("HB_DRIP_DEV_TOKEN"), os.Getenv("HB_DRIP_DEV_COOKIE")
	if !strings.HasPrefix(site, "http://localhost:") {
		t.Skip("HB_DRIP_DEV is not set")
	}
	t.Setenv("HB_HOME", t.TempDir())
	d := useDrip(t, site)
	for profile, s := range map[string]auth.Session{"default": {Token: token}, "web": {Cookies: []auth.Cookie{{Name: "__Host-drip", Value: cookie}}}} {
		s.Provider = "drip"
		if err := auth.Save(profile, s); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = auth.Delete(profile, "drip") })
	}
	sendLimits(t, "[send.drip]\nbatch = 1000\ndaily = 1000\n[send.ldc]\nbatch = 100\ndaily = 100\n")
	if out, err := runHB("whoami", "drip"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	file := table(t, "标题,总额,份数,玩法,分法,上下浮动,口令,口令提示,最低等级,允许令牌领,定时开放,截止,广场,帖子\n"+
		"普通,3,3,,,,,,,,,,,\n"+
		"均分,1,3,均分,,,,,,,,1h,是,https://linux.do/t/topic/3163356\n"+
		"浮动,3,3,拼手气,上下浮动,20,恭喜发财大吉大利 新年快乐平平安安,过年,2,否,,7d,,\n"+
		"随机切,3,3,,随机切,,,,,,"+time.Now().Add(48*time.Hour).Format("2006-01-02 15:04")+",3d,,\n")
	out, err := runHB("drip", "send", "--file", file, "--yes")
	b := dripBatch(t)
	if err != nil || b.count(sendOpen) != 4 {
		t.Fatalf("%v\n%s", err, out)
	}
	t.Log(out)
	for i, want := range []string{"3.00", "1.00", "3.00", "3.00"} {
		p, err := d.GetPacket(t.Context(), auth.Session{}, b.Rows[i].ID)
		if err != nil || p.Total != want || p.Count != 3 || p.Title != b.Rows[i].Title {
			t.Errorf("%+v %v", p, err)
		}
	}
	// the same requests again: the same packets
	for i := range b.Rows {
		b.Rows[i].State = sendOpening
	}
	if err := b.save(); err != nil {
		t.Fatal(err)
	}
	if out, err = runHB("drip", "send", "resume", b.ID, "--yes"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for i, r := range dripBatch(t).Rows {
		if r.State != sendOpen || r.ID != b.Rows[i].ID {
			t.Errorf("sent twice? %s then %s", b.Rows[i].ID, r.ID)
		}
	}
	root := func(args ...string) (string, error) {
		cmd := NewRoot()
		var out strings.Builder
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs(append(args, "--profile", "web"))
		err := cmd.Execute()
		return out.String(), err
	}
	if out, err := root("drip", "send", "--title", "网页登录", "--amount", "1", "--count", "2", "--yes"); err != nil {
		t.Errorf("by cookie: %v\n%s", err, out)
	}
	if out, err := root("drip", "send", "--title", "直发", "--amount", "1", "--count", "2", "--source", "LDC", "--yes"); os.Getenv("HB_DRIP_DEV_MERCHANT") != "" && err != nil {
		t.Errorf("LDC: %v\n%s", err, out)
	} else {
		t.Log(out, err)
	}
	// a hundred, as a person might
	var many strings.Builder
	many.WriteString("标题,总额,份数\n")
	for i := range 100 {
		fmt.Fprintf(&many, "第 %d 个,1,100\n", i+1)
	}
	if out, err := runHB("drip", "send", "--file", table(t, many.String()), "--yes"); err != nil || dripBatch(t).count(sendOpen) != 100 {
		t.Errorf("%v\n%s", err, out)
	}
	out, err = runHB("drip", "balance")
	t.Log(out, err)
}
