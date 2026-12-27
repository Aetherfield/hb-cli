package cmd

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"hb/internal/auth"
)

// dripPages answers by "METHOD /path", and keeps what it was asked.
type dripPages struct {
	t     *testing.T
	pages map[string]func(w http.ResponseWriter, r *http.Request, body map[string]any)
	asked []string
}

func (f *dripPages) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	key := r.Method + " " + strings.TrimPrefix(r.URL.Path, "/api")
	h := f.pages[key]
	if h == nil {
		f.t.Errorf("asked for %s", key)
		w.WriteHeader(404)
		return
	}
	var b map[string]any
	if r.Method == http.MethodPost {
		f.asked = append(f.asked, key)
		_ = json.NewDecoder(r.Body).Decode(&b)
	}
	h(w, r, b)
}

func (f *dripPages) says(key, answer string) {
	f.pages[key] = func(w http.ResponseWriter, _ *http.Request, _ map[string]any) { io.WriteString(w, answer) }
}

func startDripPages(t *testing.T, s auth.Session) *dripPages {
	t.Helper()
	t.Setenv("HB_HOME", t.TempDir())
	f := &dripPages{t: t, pages: map[string]func(http.ResponseWriter, *http.Request, map[string]any){}}
	f.says("GET /me", `{"user":{"id":7,"username":"me"},"balance":"50.00"}`)
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	useDrip(t, srv.URL)
	s.Provider = "drip"
	if err := auth.Save("default", s); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = auth.Delete("default", "drip") })
	sendLimits(t, dripLimits+"[send.\"某站\"]\nbatch = 100\ndaily = 100\n")
	return f
}

var dripWeb = auth.Session{Cookies: []auth.Cookie{{Name: "__Host-drip", Value: dripCookie}}}

func ownPacket(code string, over bool) string {
	return fmt.Sprintf(`{"code":%q,"currency":"drip","kind":"lucky","title":"红包%s","total":"5.00","count":5,"left":3,%s,"over":%v,"isSender":true,"sender":{"username":"me"}}`, code, code, openAt, over)
}

func TestDripPageCommandsRefuseATokenBeforeAsking(t *testing.T) {
	startDripPages(t, auth.Session{Token: dripToken}) // any request fails the test
	for _, args := range [][]string{{"sent"}, {"got"}, {"close", "aaaa", "-y"}, {"add-code", "aaaa", "恭喜发财大吉大利"}, {"payout", "aaaa", "-y"}, {"points"}, {"transfer", "@neo", "1"}} {
		if _, err := runHB(append([]string{"drip"}, args...)...); err == nil || !strings.Contains(err.Error(), "--profile web") {
			t.Errorf("%v: %v", args, err)
		}
	}
}

func TestDripSentReadsOnlyThePagesItNeeds(t *testing.T) {
	f := startDripPages(t, dripWeb)
	var after []string
	f.pages["GET /mine"] = func(w http.ResponseWriter, r *http.Request, _ map[string]any) {
		q := r.URL.Query()
		after = append(after, q.Get("after"))
		if q.Get("kind") != "" {
			io.WriteString(w, `{"sum":{"n":1,"drip":"1.00","ldc":"0.00"},"items":[{"code":"aaaa","currency":"points","unit":"瓜子","kind":"lucky","title":"t","total":"9","count":3,"left":0,"sender":"neo","over":true,"amount":"3","at":"2026-12-23T05:00:00Z"}],"more":false}`)
			return
		}
		sum := `"sum":{"n":70,"drip":"9.00","ldc":"1.00"},`
		if q.Get("after") != "" {
			sum = ""
		}
		var items []string
		for i := range 30 {
			items = append(items, fmt.Sprintf(`{"code":"p%dx%02d","currency":"drip","kind":"lucky","title":"t","total":"5.00","count":5,"left":2,"over":false,"amount":null,"at":"2026-12-23T05:00:00Z"}`, len(after), i))
		}
		io.WriteString(w, `{`+sum+`"items":[`+strings.Join(items, ",")+`],"more":true}`)
	}
	out, err := runHB("drip", "sent", "--limit", "40")
	if err != nil || strings.Join(after, ",") != ",p1x29" || strings.Count(out, "剩 2/5 份") != 40 || !strings.Contains(out, "一共发了 70 个") || !strings.Contains(out, "--limit") {
		t.Errorf("%v, pages %q\n%s", err, after, out)
	}
	if out, err = runHB("drip", "got"); err != nil || !strings.Contains(out, "领到 3 瓜子") || !strings.Contains(out, "@neo") {
		t.Errorf("%v\n%s", err, out)
	}
}

func TestDripClose(t *testing.T) {
	f := startDripPages(t, dripWeb)
	f.says("GET /packets/aaaa", ownPacket("aaaa", false))
	f.says("GET /packets/bbbb", ownPacket("bbbb", true))
	f.says("GET /packets/cccc", ownPacket("cccc", false))
	f.says("GET /packets/dddd", strings.Replace(ownPacket("dddd", false), `"isSender":true`, `"isSender":false`, 1))
	lost := true
	f.pages["POST /packets/aaaa/close"] = func(w http.ResponseWriter, _ *http.Request, _ map[string]any) {
		if lost { // closing is the same however often: it is asked again
			lost = false
			w.WriteHeader(502)
			return
		}
		io.WriteString(w, `{"balance":"53.00"}`)
	}
	f.pages["POST /packets/cccc/close"] = func(w http.ResponseWriter, _ *http.Request, _ map[string]any) {
		w.WriteHeader(409)
		io.WriteString(w, `{"error":"entered"}`)
	}
	if _, err := runHB("drip", "close", "aaaa"); err == nil || len(f.asked) != 0 {
		t.Errorf("not confirmed: %v %v", err, f.asked)
	}
	if _, err := runHB("drip", "close", "aaaa", "dddd", "-y"); err == nil || !strings.Contains(err.Error(), "不是这个号发的") || len(f.asked) != 0 {
		t.Errorf("someone else's: %v %v", err, f.asked)
	}
	out, err := runHB("drip", "close", "aaaa", "bbbb", "cccc", "aaaa", "-y")
	if err == nil || strings.Join(f.asked, " ") != "POST /packets/aaaa/close POST /packets/aaaa/close POST /packets/cccc/close" || !strings.Contains(out, "结束了 红包aaaa") || !strings.Contains(out, "已经有人参加") {
		t.Errorf("%v %v\n%s", err, f.asked, out)
	}
	if out, err = runHB("drip", "close", "bbbb"); err != nil || !strings.Contains(out, "都已经结束了") {
		t.Errorf("%v\n%s", err, out)
	}
	for _, args := range [][]string{{}, {"aaaa", "--batch", "261225-1a2b3c"}} {
		if _, err := runHB(append([]string{"drip", "close"}, args...)...); err == nil {
			t.Errorf("%v must be refused", args)
		}
	}
}

func TestDripAddCodeAndPayout(t *testing.T) {
	f := startDripPages(t, dripWeb)
	f.pages["POST /packets/aaaa/passwords"] = func(w http.ResponseWriter, _ *http.Request, b map[string]any) {
		if fmt.Sprint(b["passwords"]) != "[恭喜发财大吉大利 新年快乐平平安安]" {
			t.Errorf("sent %v", b)
		}
		io.WriteString(w, `{"count":3}`)
	}
	if out, err := runHB("drip", "add-code", "aaaa", "恭喜发财大吉大利", "新年快乐平平安安"); err != nil || !strings.Contains(out, "3 个口令") {
		t.Errorf("%v\n%s", err, out)
	}
	if _, err := runHB("drip", "add-code", "aaaa", "短"); err == nil || len(f.asked) != 1 {
		t.Errorf("%v %v", err, f.asked)
	}
	f.says("GET /packets/aaaa", ownPacket("aaaa", false))
	if _, err := runHB("drip", "payout", "aaaa", "-y"); err == nil || !strings.Contains(err.Error(), "三方积分") {
		t.Errorf("雨额: %v", err)
	}
	f.says("GET /packets/aaaa", strings.Replace(ownPacket("aaaa", false), `"drip"`, `"ldc"`, 1))
	f.says("POST /packets/aaaa/resume", `{"paused":"余额不足","unpaid":2,"tried":3,"done":1}`)
	if out, err := runHB("drip", "payout", "aaaa", "-y"); err != nil || !strings.Contains(out, "付成 1 份，还有 2 份") || !strings.Contains(out, "余额不足") {
		t.Errorf("%v\n%s", err, out)
	}
}

func TestDripTransferIsGivenOnce(t *testing.T) {
	f := startDripPages(t, dripWeb)
	f.says("GET /users", `{"items":[{"id":8,"username":"neo2"},{"id":9,"username":"Neo"}]}`)
	f.says("GET /card/025412345678", `{"id":9,"username":"Neo"}`)
	var sent []map[string]any
	answer := func(int) (int, string) { return 200, `{"balance":"45.00"}` }
	f.pages["POST /transfer"] = func(w http.ResponseWriter, _ *http.Request, b map[string]any) {
		sent = append(sent, b)
		status, text := answer(len(sent))
		w.WriteHeader(status)
		io.WriteString(w, text)
	}
	asked, say := "", error(nil)
	old := askDrip
	askDrip = func(q, _ string) error { asked = q; return say }
	t.Cleanup(func() { askDrip = old })

	// lost twice: the same number all along
	answer = func(n int) (int, string) {
		if n < 3 {
			return 502, "<html>"
		}
		return 200, `{"balance":"45.00"}`
	}
	out, err := runHB("drip", "transfer", "0254 1234-5678", "5", "--remark", " 奶  茶 ")
	if err != nil || !strings.Contains(asked, "转 5.00 雨额给 @Neo") || !strings.Contains(out, "还有 45.00") || len(sent) != 3 {
		t.Fatalf("%v, asked %q, sent %d\n%s", err, asked, len(sent), out)
	}
	for _, b := range sent {
		if b["no"] != sent[0]["no"] || b["amount"] != "5.00" || b["to"] != 9.0 || b["remark"] != "奶 茶" {
			t.Errorf("%v", b)
		}
	}
	// lost for good: the number is told, and taken up again
	sent = nil
	answer = func(int) (int, string) { return 502, "" }
	_, err = runHB("drip", "transfer", "@neo", "5")
	if err == nil {
		t.Fatal("no error")
	}
	id := regexp.MustCompile(`--id ([0-9a-f-]{36})`).FindStringSubmatch(err.Error())
	if id == nil || id[1] != sent[0]["no"] {
		t.Fatalf("%v", err)
	}
	answer = func(int) (int, string) { return 200, `{"balance":"45.00"}` }
	if _, err = runHB("drip", "transfer", "@neo", "5", "--id", id[1]); err != nil || sent[len(sent)-1]["no"] != id[1] {
		t.Errorf("%v %v", err, sent)
	}
	// refused, or not sent at all
	sent = nil
	answer = func(int) (int, string) { return 409, `{"error":"balance"}` }
	if _, err = runHB("drip", "transfer", "@neo", "5"); err == nil || !strings.Contains(err.Error(), "雨额不够") || len(sent) != 1 {
		t.Errorf("%v, sent %d", err, len(sent))
	}
	sent, say = nil, fmt.Errorf("已取消")
	for _, args := range [][]string{{"@neo", "5"}, {"@ne", "5"}, {"@neo", "0"}, {"@neo", "1.234"}, {"@neo", "5", "--id", "x"}, {"@neo", "5", "--remark", strings.Repeat("长", 61)}} {
		if _, err := runHB(append([]string{"drip", "transfer"}, args...)...); err == nil || len(sent) != 0 {
			t.Errorf("%v: %v, sent %d", args, err, len(sent))
		}
	}
}

func TestDripSendInPointsWithACoverAndALink(t *testing.T) {
	f := startDripPages(t, dripWeb)
	f.says("GET /checks", `{"on":["cap"]}`)
	f.says("GET /points", `{"items":[{"id":"id-1","name":"某站","unit":"瓜子","step":100,"host":"p.example","account":"me"},{"id":"id-2","name":"没钥匙","unit":"x","step":1,"host":"q.example","account":null}]}`)
	var sent map[string]any
	status, answer := 200, `{"code":"2026","again":false}`
	f.pages["POST /packets"] = func(w http.ResponseWriter, _ *http.Request, b map[string]any) {
		sent = b
		w.WriteHeader(status)
		io.WriteString(w, answer)
	}
	send := func(more ...string) (string, error) {
		return runHB(append([]string{"drip", "send", "--title", "t", "--amount", "10", "--count", "3", "--yes"}, more...)...)
	}
	for want, more := range map[string][]string{
		"没有「谁」":        {"--source", "积分:谁"},
		"还没有存":         {"--source", "积分:没钥匙"},
		"整数倍":          {"--source", "积分:某站", "--amount", "10.5"},
		"每份至少":         {"--source", "积分:某站", "--count", "11"},
		"altcha 现在没有开": {"--set", "人机验证=cap altcha"},
		"「自选链接」只能写":    {"--set", "自选链接=Open"},
		"「封面」只能写":      {"--set", "封面=绿"},
	} {
		if out, err := send(more...); err == nil || !strings.Contains(err.Error(), want) || sent != nil {
			t.Errorf("%v: %v, sent %v\n%s", more, err, sent, out)
		}
	}
	out, err := send("--source", "积分：某站", "--mode", "均分", "--set", "封面=夜蓝", "--set", "自选链接=2026", "--set", "人机验证=cap")
	if err != nil || sent["currency"] != "points" || sent["points"] != "id-1" || sent["cover"] != "night" || sent["link"] != "2026" || !strings.Contains(out, "10.00 某站") {
		t.Errorf("%v %v\n%s", err, sent, out)
	}
	// a link of someone else's: this one is refused, for good
	status, answer = 409, `{"error":"link"}`
	if _, err = send("--set", "自选链接=2026"); err == nil || dripBatchOf(t, sendFailed) != 1 {
		t.Errorf("%v", err)
	}
	if _, err = runHB("drip", "send", "--yes", "--file", table(t, "标题,总额,份数,自选链接\na,1,1,same\nb,1,1,same\n")); err == nil || !strings.Contains(err.Error(), "不止一次") {
		t.Errorf("%v", err)
	}
}

func dripBatchOf(t *testing.T, state string) (n int) {
	origin, _ := dripOrigin()
	all, err := batchesOf(origin)
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range all {
		n += b.count(state)
	}
	return n
}

func TestDripLiveGoesOnAfterALostLine(t *testing.T) {
	f := startDripPages(t, dripWeb)
	old := dripWait
	dripWait = 0
	t.Cleanup(func() { dripWait = old })
	left, lines := 3, 0
	f.pages["GET /packets/aaaa"] = func(w http.ResponseWriter, _ *http.Request, _ map[string]any) {
		io.WriteString(w, strings.Replace(ownPacket("aaaa", false), `"left":3`, fmt.Sprintf(`"left":%d`, left), 1))
	}
	f.pages["GET /packets/aaaa/live"] = func(w http.ResponseWriter, r *http.Request, _ map[string]any) {
		if r.Header.Get("Cookie") != "" {
			t.Error("the login is not sent")
		}
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		lines++
		say := func(s string) { _ = ws.Write(r.Context(), websocket.MessageText, []byte(s)) }
		if lines == 1 {
			say(`{"left":2,"taker":{"username":"u1","amount":"1.00","at":"2026-12-23T05:00:00Z","ms":3}}`)
			left = 1
			ws.Close(websocket.StatusGoingAway, "")
			return
		}
		say(`{"left":0,"taker":{"username":"u3","amount":"2.00","at":"2026-12-23T05:00:00Z","ms":3}}`)
		time.Sleep(50 * time.Millisecond)
		ws.CloseNow()
	}
	out, err := runHB("drip", "live", "aaaa")
	if err != nil || lines != 2 || !strings.Contains(out, "u1 1.00 雨额") || !strings.Contains(out, "断线的时候有人领了，现在剩 1 份") || !strings.Contains(out, "u3 2.00") || !strings.Contains(out, "抢完了") {
		t.Errorf("%v, %d lines\n%s", err, lines, out)
	}
}

// TestDripPagesOnARealDrip is TestDripSendOnARealDrip for the rest. It needs
// user 8, "neo", with the card 0254 0000 0008 there.
func TestDripPagesOnARealDrip(t *testing.T) {
	site, cookie := os.Getenv("HB_DRIP_DEV"), os.Getenv("HB_DRIP_DEV_COOKIE")
	if !strings.HasPrefix(site, "http://localhost:") {
		t.Skip("HB_DRIP_DEV is not set")
	}
	t.Setenv("HB_HOME", t.TempDir())
	d := useDrip(t, site)
	s := auth.Session{Provider: "drip", Cookies: []auth.Cookie{{Name: "__Host-drip", Value: cookie}}}
	if err := auth.Save("default", s); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = auth.Delete("default", "drip") })
	sendLimits(t, dripLimits)
	old := askDrip
	askDrip = func(string, string) error { return nil }
	t.Cleanup(func() { askDrip = old })
	run := func(want string, args ...string) {
		t.Helper()
		out, err := runHB(append([]string{"drip"}, args...)...)
		if err != nil || !strings.Contains(out, want) {
			t.Errorf("%v: %v, want %q\n%s", args, err, want, out)
		}
	}
	balance := func() string {
		me, err := d.GetMe(t.Context(), s)
		if err != nil {
			t.Fatal(err)
		}
		return me.Balance
	}
	run("", "checks")
	run("", "points")
	link := fmt.Sprintf("t%d", time.Now().UnixNano()%1e12)
	before := balance()
	run("/r/"+link, "send", "--title", "自选", "--amount", "2", "--count", "2", "--password", "恭喜发财大吉大利", "--set", "封面=酒红", "--set", "自选链接="+link, "--yes")
	run("自选", "show", link)
	run("2 个口令", "add-code", link, "新年快乐平平安安")
	run(link, "sent", "--limit", "5")
	if out, err := runHB("drip", "send", "--title", "撞了", "--amount", "2", "--count", "2", "--set", "自选链接="+link, "--yes"); err == nil || !strings.Contains(out, "已经有人用了") {
		t.Errorf("a link twice: %v\n%s", err, out)
	}
	run("结束了 自选", "close", link, "-y")
	run("都已经结束了", "close", link)
	if now := balance(); now != before {
		t.Errorf("%s, then %s: closing gives all back", before, now)
	}
	run("雨额给 @neo", "transfer", "0254 0000 0008", "0.01")
	id := "00000000-0000-4000-8000-" + fmt.Sprintf("%012d", time.Now().UnixNano()%1e12)
	run("雨额给 @neo", "transfer", "@NEO", "0.02", "--id", id)
	once := balance()
	run("雨额给 @neo", "transfer", "@neo", "0.02", "--id", id)
	if now := balance(); now != once {
		t.Errorf("given twice: %s, then %s", once, now)
	}
	if _, err := runHB("drip", "transfer", "@neo", "0.03", "--id", id); err == nil || !strings.Contains(err.Error(), "单号") {
		t.Errorf("another amount: %v", err)
	}
	live := "l" + link[1:]
	run("/r/"+live, "send", "--title", "看着", "--amount", "0.5", "--count", "1", "--set", "自选链接="+live, "--yes")
	var seen strings.Builder
	done := make(chan error)
	go func() { done <- watchDrip(t.Context(), &seen, d, live) }()
	time.Sleep(2 * time.Second)
	if _, err := d.Claim(t.Context(), s, live, ""); err != nil {
		t.Error(err)
	}
	select {
	case err := <-done:
		if err != nil || !strings.Contains(seen.String(), "me 0.50 雨额") || !strings.Contains(seen.String(), "抢完了") {
			t.Errorf("live: %v\n%s", err, seen.String())
		}
	case <-time.After(10 * time.Second):
		t.Error("live: nothing heard")
	}
	run("领到 0.50 雨额", "got")
}
