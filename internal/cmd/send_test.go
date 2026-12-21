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
	"time"

	"hb/internal/auth"
	"hb/internal/httpx"
	"hb/internal/provider/lafish"
)

// sendSite is a lafish that makes and opens packets, each request once.
type sendSite struct {
	made    map[string]string // request ID -> packet ID
	bodies  map[string]map[string]any
	open    map[string]int // packet ID -> times it was really opened
	version map[string]int
	reads   int // of a packet, as anyone
	fish    int64
	merch   string
	user    string
	closed  bool // the site's switches are all off
	// answers to give instead: before it is done, or after
	refuse func(r *http.Request, body map[string]any) (status int, code, message string)
	lose   func(r *http.Request) bool
}

func newSendSite(t *testing.T) (*sendSite, *auth.Session) {
	t.Helper()
	f := &sendSite{made: map[string]string{}, bodies: map[string]map[string]any{}, open: map[string]int{}, version: map[string]int{}, fish: 10000, user: "u1",
		merch: `{"currentMerchantId":"m1","items":[{"id":"m1","credentialVerification":{"status":"passed"},"publicationEligibility":{"allowed":true,"reason":null}}]}`}
	t.Setenv("HB_HOME", t.TempDir())
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	t.Setenv(lafish.EnvOrigin, srv.URL)
	s := &auth.Session{Cookies: []auth.Cookie{{Name: "hb_session", Value: "x"}}, CSRF: "c", Site: srv.URL}
	oldSession, oldPause, oldCheck := claimSession, sendPause, checkWait
	claimSession = func(context.Context) (lafishSession, error) {
		return lafishSession{lf: &lafish.Lafish{HTTP: httpx.New()}, s: *s}, nil
	}
	sendPause, checkWait = 0, time.Millisecond
	t.Cleanup(func() { claimSession, sendPause, checkWait, flagJSON = oldSession, oldPause, oldCheck, false })
	return f, s
}

func (f *sendSite) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	if r.Method == http.MethodPost {
		_ = json.NewDecoder(r.Body).Decode(&body)
	}
	if f.refuse != nil {
		if status, code, message := f.refuse(r, body); status != 0 {
			w.WriteHeader(status)
			fmt.Fprintf(w, `{"error":{"code":%q,"message":%q}}`, code, message)
			return
		}
	}
	path := strings.TrimPrefix(r.URL.Path, "/api")
	id := strings.TrimSuffix(strings.TrimPrefix(path, "/me/activities/"), "/open")
	answer := ""
	packet := func(id string) string {
		opened := "null"
		if f.open[id] > 0 {
			opened = `"` + time.Now().UTC().Format(time.RFC3339) + `"`
		}
		config, _ := json.Marshal(f.bodies[id])
		return fmt.Sprintf(`{"activity":{"id":%q,"title":"t","version":%d,"openedAt":%s,"config":%s}}`, id, f.version[id], opened, config)
	}
	switch {
	case path == "/session":
		answer = fmt.Sprintf(`{"user":{"id":%q,"username":"me"},"csrfToken":"c"}`, f.user)
	case path == "/me/balance/hongbao":
		answer = fmt.Sprintf(`{"enabled":true,"available":true,"availableMinor":%d,"raise":true,"page":true,"pageEnabled":true,"convert":{"feePercent":2.5}}`, f.fish)
		if f.closed {
			answer = fmt.Sprintf(`{"enabled":false,"available":false,"availableMinor":%d,"raise":false}`, f.fish)
		}
	case path == "/me/merchants":
		answer = f.merch
	case path == "/me/points-keys":
		answer = `{"items":[{"system":{"id":"p1","name":"D币","unit":"D币","step":100,"status":"online"},"key":{"status":"ok"}},
			{"system":{"id":"p2","name":"停了","unit":"x","step":1,"status":"paused"},"key":{"status":"ok"}}]}`
	case path == "/activities" && r.Method == http.MethodPost:
		req := body["requestId"].(string)
		if f.made[req] == "" {
			id := fmt.Sprintf("00000000-0000-4000-8000-%012d", len(f.made)+1)
			f.made[req], f.bodies[id], f.version[id] = id, body["activity"].(map[string]any), 1
		}
		answer = packet(f.made[req])
	case strings.HasSuffix(path, "/open"):
		if f.open[id] == 0 {
			f.open[id]++
			f.version[id]++
		}
		answer = packet(id)
	case f.bodies[strings.TrimPrefix(path, "/activities/")] != nil:
		id := strings.TrimPrefix(path, "/activities/")
		f.reads++
		b := f.bodies[id]
		take := "direct"
		if l, _ := b["passwords"].([]any); len(l) > 0 {
			take = "password"
		}
		funding, money := b["funding"], b["money"].(map[string]any)
		pub, _ := json.Marshal(map[string]any{"id": id, "title": b["title"], "participationMode": take, "funding": funding,
			"author": map[string]any{"username": "me", "displayName": "我"}, "reward": map[string]any{"mode": money["mode"], "totalAmount": money["totalAmount"], "count": money["count"]}})
		answer = `{"activity":` + string(pub) + `}`
	case f.bodies[id] != nil:
		answer = packet(id)
	default:
		w.WriteHeader(http.StatusNotFound)
		io.WriteString(w, `{"error":{"code":"ACTIVITY_NOT_FOUND","message":"没有这个红包"}}`)
		return
	}
	if f.lose != nil && f.lose(r) {
		w.WriteHeader(http.StatusBadGateway) // it was done; the answer is lost
		return
	}
	io.WriteString(w, answer)
}

func sendLimits(t *testing.T, toml string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(os.Getenv("HB_HOME"), "config.toml"), []byte(toml), 0o600); err != nil {
		t.Fatal(err)
	}
}

const fishLimits = "[send.\"🐟\"]\nbatch = 50\ndaily = 60\n[send.ldc]\nbatch = 50\ndaily = 50\n"

func table(t *testing.T, text string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "红包.csv")
	if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestSendOneAndMany(t *testing.T) {
	f, s := newSendSite(t)
	one := []string{"send", "--title", "晚上好", "--amount", "10", "--count", "20"}
	refused := func(want string, args ...string) {
		t.Helper()
		if _, err := runCmd(t, args...); err == nil || !strings.Contains(err.Error(), want) || len(f.made) != 0 {
			t.Errorf("%v: %v, made %d", args, err, len(f.made))
		}
	}
	with := func(more ...string) []string { return append(append([]string{}, one...), more...) }
	refused("至少写上", "send")
	refused("要你确认", one...)
	refused("设上限", with("--yes")...)
	refused("不能和发送的选项", with("--yes", "--check")...)
	refused("没有「乱写」", with("--check", "--set", "乱写=1")...)
	sendLimits(t, "[send.\"🐟\"]\nbatch = 9\ndaily = 60\n")
	refused("一次上限 9.00", with("--yes")...)
	sendLimits(t, fishLimits)
	f.fish = 999
	refused("🐟不够", with("--yes")...)
	f.fish = 10000
	token := *s
	*s = auth.Session{Token: "hbp_x", Site: s.Site}
	refused("cookie", with("--yes")...)
	*s = token
	refused("第 3 行「总额」", "send", "--file", table(t, "标题,总额,份数\n一,1,1\n二,x,1\n"), "--yes")

	out, err := runCmd(t, with("--check")...)
	if err != nil || len(f.made) != 0 || !strings.Contains(out, "合计 10.00 🐟，可用 100.00") || !strings.Contains(out, "没有口令") {
		t.Fatalf("--check: %v\n%s", err, out)
	}
	if out, err = runCmd(t, with("--yes")...); err != nil || len(f.open) != 1 || !strings.Contains(out, "✓ 晚上好") {
		t.Fatalf("%v\n%s", err, out)
	}

	dir := filepath.Dir(table(t, ""))
	_ = os.WriteFile(filepath.Join(dir, "共用.toml"), []byte("来源 = \"LDC\"\n广场 = true\n截止 = \"3d\"\n"), 0o600)
	_ = os.WriteFile(filepath.Join(dir, "单独.toml"), []byte("玩法 = \"均分\"\n"), 0o600)
	file := filepath.Join(dir, "a.csv")
	_ = os.WriteFile(file, []byte("标题,总额,份数,口令,模板,广场\n一,5,5,恭喜发财大吉,,\n二,6,3,,单独.toml,\n三,7,1,,,否\n"), 0o600)
	if out, err = runCmd(t, "send", "--file", file, "--template", filepath.Join(dir, "共用.toml"), "--set", "等级=2 3", "--yes"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	got := func(n int) map[string]any { return f.bodies[fmt.Sprintf("00000000-0000-4000-8000-%012d", n)] }
	if b := got(2); b["merchantId"] != "m1" || b["joinSquare"] != true || b["participationMode"] != "password" || fmt.Sprint(b["scope"]) != "map[levels:[2 3]]" {
		t.Errorf("shared template: %v", b)
	}
	if b := got(3); b["funding"] != "balance" || b["money"].(map[string]any)["mode"] != "fixed" || b["joinSquare"] != false {
		t.Errorf("its own template stands in for the shared one: %v", b)
	}
	if b := got(4); b["joinSquare"] != false || b["merchantId"] != "m1" {
		t.Errorf("the row's word is the last: %v", b)
	}
	if len(f.open) != 4 {
		t.Errorf("opened %v", f.open)
	}
	// 10 + 6 🐟 so far today: the day's cap counts them
	if _, err := runCmd(t, "send", "--title", "a", "--amount", "45", "--count", "1", "--yes"); err == nil || !strings.Contains(err.Error(), "今天已经发了 16.00 🐟") {
		t.Error(err)
	}
	// no 口令 on this computer
	files, _ := filepath.Glob(filepath.Join(os.Getenv("HB_HOME"), "send", "*", "*.json"))
	for _, p := range files {
		if raw, _ := os.ReadFile(p); strings.Contains(string(raw), "恭喜发财") {
			t.Errorf("%s has the 口令", p)
		}
	}
	if len(files) != 2 {
		t.Errorf("batches %v", files)
	}
}

func TestSendNeverTwice(t *testing.T) {
	f, _ := newSendSite(t)
	sendLimits(t, fishLimits)
	file := table(t, "标题,总额,份数,口令\n一,5,5,恭喜发财大吉\n二,6,3,\n三,7,1,\n")
	batch := func() string {
		all, err := batches()
		if err != nil || len(all) == 0 {
			t.Fatal(all, err)
		}
		return all[0].ID
	}
	once := func(n int) {
		t.Helper()
		if len(f.made) != 3 || len(f.open) != n {
			t.Fatalf("made %d, opened %d", len(f.made), len(f.open))
		}
		for id, k := range f.open {
			if k != 1 {
				t.Errorf("%s opened %d times", id, k)
			}
		}
	}

	// every answer lost once: asked again as the same request
	seen := map[string]bool{}
	f.lose = func(r *http.Request) bool {
		k := r.Method + r.URL.Path + fmt.Sprint(len(f.made))
		again := seen[k]
		seen[k] = true
		return r.Method == http.MethodPost && !again
	}
	if out, err := runCmd(t, "send", "--file", file, "--yes"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	once(3)

	// the line goes dead after the second draft is made
	reset := func() {
		f.made, f.bodies, f.open, f.version, f.lose, f.refuse = map[string]string{}, map[string]map[string]any{}, map[string]int{}, map[string]int{}, nil, nil
		_ = os.RemoveAll(filepath.Join(os.Getenv("HB_HOME"), "send"))
	}
	reset()
	f.lose = func(r *http.Request) bool { return len(f.made) >= 2 }
	if _, err := runCmd(t, "send", "--file", file, "--yes"); err == nil || !strings.Contains(err.Error(), "不知道建好没有") {
		t.Fatal(err)
	}
	id := batch()
	f.lose = nil
	if out, _ := runCmd(t, "send", "status", id); !strings.Contains(out, "草稿 1 · 还没建 1 · 结果不明 1") {
		t.Errorf("status: %s", out)
	}
	raw, _ := os.ReadFile(file)
	_ = os.WriteFile(file, []byte(strings.Replace(string(raw), "二,6", "二,9", 1)), 0o600)
	if _, err := runCmd(t, "send", "resume", id, "--yes"); err == nil || !strings.Contains(err.Error(), "和当时的内容不一样") {
		t.Fatal(err)
	}
	_ = os.WriteFile(file, raw, 0o600)
	f.user = "u2"
	if _, err := runCmd(t, "send", "resume", id, "--yes"); err == nil || !strings.Contains(err.Error(), "换回那个账号") {
		t.Fatal(err)
	}
	f.user = "u1"
	if out, err := runCmd(t, "send", "resume", id, "--yes"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	once(3)
	if out, err := runCmd(t, "send", "resume", id, "--yes"); err != nil || !strings.Contains(out, "已经发完") {
		t.Errorf("%v %s", err, out)
	}
	once(3)

	// it goes dead at an opening: that one was opened, and is not asked again
	reset()
	f.lose = func(r *http.Request) bool { return len(f.open) >= 2 }
	if _, err := runCmd(t, "send", "--file", file, "--yes"); err == nil || !strings.Contains(err.Error(), "不知道开放了没有") {
		t.Fatal(err)
	}
	f.lose = nil
	// signed out meanwhile: what is unsure stays unsure
	f.refuse = func(r *http.Request, _ map[string]any) (int, string, string) {
		if strings.HasPrefix(r.URL.Path, "/api/me/activities") {
			return 401, "UNAUTHENTICATED", "请先登录"
		}
		return 0, "", ""
	}
	if _, err := runCmd(t, "send", "resume", batch(), "--yes"); err == nil || !strings.Contains(err.Error(), "不知道开放了没有") {
		t.Fatal(err)
	}
	f.refuse = nil
	if out, err := runCmd(t, "send", "resume", batch(), "--yes"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	once(3)
}

func TestSendRefusals(t *testing.T) {
	f, _ := newSendSite(t)
	sendLimits(t, fishLimits)
	file := table(t, "标题,总额,份数\n一,5,5\n二,6,3\n三,7,1\n")
	latest := func() *sendBatch { all, _ := batches(); return all[0] }

	// one the site will not have: the others wait as drafts, as nobody was asked
	f.refuse = func(r *http.Request, b map[string]any) (int, string, string) {
		if a, ok := b["activity"].(map[string]any); ok && a["title"] == "二" {
			return 400, "INVALID_ACTIVITY", "这个不行"
		}
		return 0, "", ""
	}
	out, err := runCmd(t, "send", "--file", file, "--yes")
	if err == nil || len(f.open) != 0 || len(f.made) != 2 || !strings.Contains(out, "第 3 行「二」lafish 不收：这个不行") {
		t.Fatalf("%v\n%s", err, out)
	}

	// an opening refused is a draft still, and the rest are left alone
	f.refuse = func(r *http.Request, _ map[string]any) (int, string, string) {
		if strings.HasSuffix(r.URL.Path, "/open") && len(f.open) == 1 {
			return 409, "BALANCE_INSUFFICIENT", "🐟额可用不够，草稿已保存。"
		}
		return 0, "", ""
	}
	if _, err = runCmd(t, "send", "--file", file, "--yes"); err == nil || !strings.Contains(err.Error(), "可用不够") {
		t.Fatal(err)
	}
	if b := latest(); b.count(sendOpen) != 1 || b.count(sendDraft) != 2 {
		t.Errorf("%s", b.summary())
	}

	// changed on the page since: hb does not open what it was not shown
	f.refuse = nil
	b := latest()
	b.Rows[1].State = sendOpening
	if err := b.save(); err != nil {
		t.Fatal(err)
	}
	f.version[b.Rows[1].ID] = 7
	if _, err = runCmd(t, "send", "resume", b.ID, "--yes"); err == nil || !strings.Contains(err.Error(), "网页上改过") {
		t.Error(err)
	}

	// a merchant being checked is waited for
	tries := 0
	f.refuse = func(r *http.Request, _ map[string]any) (int, string, string) {
		if strings.HasSuffix(r.URL.Path, "/open") {
			if tries++; tries < 3 {
				return 409, "MERCHANT_CREDENTIALS_CHECKING", "正在检查"
			}
		}
		return 0, "", ""
	}
	if out, err := runCmd(t, "send", "--title", "a", "--source", "LDC", "--amount", "1", "--count", "1", "--yes"); err != nil {
		t.Errorf("%v\n%s", err, out)
	}
	f.refuse = nil

	for args, want := range map[string]string{
		"积分:没有": "没有「没有」的密钥", "积分:停了": "用不了", "积分:D币": "每份至少 1.00 D币",
	} {
		if _, err := runCmd(t, "send", "--check", "--title", "a", "--source", args, "--amount", "2", "--count", "3"); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", args, err)
		}
	}
	f.merch = `{"currentMerchantId":null,"items":[]}`
	if _, err := runCmd(t, "send", "--check", "--title", "a", "--source", "LDC", "--amount", "2", "--count", "2"); err == nil || !strings.Contains(err.Error(), "还没有配置") {
		t.Error(err)
	}
}

func TestSendDraftsAndCopies(t *testing.T) {
	f, _ := newSendSite(t)
	sendLimits(t, fishLimits)
	out, err := runCmd(t, "send", "--title", "原来的", "--amount", "3", "--count", "3", "--password", "恭喜发财大吉", "--set", "广场=是", "--draft", "--yes")
	if err != nil || len(f.made) != 1 || len(f.open) != 0 || !strings.Contains(out, "草稿 1") {
		t.Fatalf("%v\n%s", err, out)
	}
	id := "00000000-0000-4000-8000-000000000001"
	to := filepath.Join(t.TempDir(), "晚安.toml")
	if _, err := runCmd(t, "send", "--from", id, "--save-template", to); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(to)
	if !strings.Contains(string(raw), "标题 = '原来的'") || strings.Contains(string(raw), "恭喜发财") {
		t.Errorf("template:\n%s", raw)
	}
	if _, err := runCmd(t, "send", "--from", id, "--save-template", to); err == nil || !strings.Contains(err.Error(), "已经有了") {
		t.Error(err)
	}
	flagJSON = false
	out, err = runCmd(t, "send", "--from", id, "--title", "再来一个", "--yes", "--json")
	if err != nil || len(f.open) != 1 || !strings.Contains(out, `"state": "open"`) {
		t.Fatalf("%v\n%s", err, out)
	}
	if b := f.bodies["00000000-0000-4000-8000-000000000002"]; b["title"] != "再来一个" || fmt.Sprint(b["passwords"]) != "[恭喜发财大吉]" || b["joinSquare"] != true {
		t.Errorf("%v", b)
	}
}

// What the site has switched off is said before anything is made.
func TestSendSwitchedOff(t *testing.T) {
	f, _ := newSendSite(t)
	sendLimits(t, fishLimits)
	file := table(t, "标题,来源,总额,份数,允许加注,附带网页,没有账户改发🐟\n甲,LDC,1,1,,,\n乙,🐟,1,1,是,,\n丙,LDC,1,1,,https://a.example/x,\n丁,LDC,1,1,,,是\n")
	if out, err := runCmd(t, "send", "--file", file, "--check"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	f.closed = true
	for _, how := range []string{"--check", "--yes"} {
		_, err := runCmd(t, "send", "--file", file, how)
		if err == nil {
			t.Fatal(how, "went ahead")
		}
		for _, want := range []string{"🐟额红包暂时关闭", "「乙」lafish 的加注", "「丙」lafish 的附带网页", "「丁」lafish 现在没有"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("%s: no %q in %v", how, want, err)
			}
		}
	}
	if len(f.made) > 0 {
		t.Error("made", f.made)
	}
	// a plain LDC one needs none of them
	if out, err := runCmd(t, "send", "--title", "a", "--source", "LDC", "--amount", "1", "--count", "1", "--yes"); err != nil {
		t.Errorf("%v\n%s", err, out)
	}
}

func TestSendExport(t *testing.T) {
	f, _ := newSendSite(t)
	sendLimits(t, fishLimits)
	out, err := runCmd(t, "send", "--file", table(t, "标题,总额,份数,口令\n[甲],1,1,\n乙,2.5,2,恭喜发财大吉 万事如意顺利\n"), "--yes")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	all, err := batches()
	if err != nil || len(all) != 1 {
		t.Fatal(all, err)
	}
	b := all[0]
	b.Rows = append(b.Rows, sendRow{Title: "丙", State: sendDraft, ID: b.Rows[0].ID})
	if err := b.save(); err != nil {
		t.Fatal(err)
	}
	copied := ""
	old := copyText
	copyText = func(s string) error { copied = s; return nil }
	defer func() { copyText = old }()
	one, two := packetLink(b.Rows[0].ID), packetLink(b.Rows[1].ID)
	export := func(more ...string) string {
		t.Helper()
		copied = ""
		out, err := runCmd(t, append([]string{"send", "export", b.ID, "--copy"}, more...)...)
		if err != nil {
			t.Fatalf("%v: %v\n%s", more, err, out)
		}
		return copied
	}
	for _, c := range []struct {
		want string
		args []string
	}{
		{one + "\n" + two + "\n", nil},
		{two + "\n", []string{"--only", "2-9"}},
		{one + "\n", []string{"--only", "1"}},
		{one + "\n" + two + "\n" + one + "\n", []string{"--drafts"}},
		{one + "\n" + two + "\n" + two + "\n", []string{two}}, // links too
		{"【[甲]】\n" + one + "\n\n【乙】\n" + two + "\n口令：恭喜发财大吉\n", []string{"--as", "网页口令"}},
		{"\ufeff标题,总额,来源,份数,链接\n[甲],1.00,🐟,1," + one + "\n乙,2.50,🐟,2," + two + "\n", []string{"--as", "表格"}},
		{"\ufeff标题,总额,来源,份数,链接,口令\n[甲],1.00,🐟,1," + one + ",\n乙,2.50,🐟,2," + two + ",恭喜发财大吉 万事如意顺利\n", []string{"--as", "csv", "--passwords"}},
	} {
		if got := export(c.args...); got != c.want {
			t.Errorf("%v:\n%q\n%q", c.args, got, c.want)
		}
	}
	for _, c := range []struct {
		args       []string
		start, end string
		has        string
		n          int // how many
	}{
		{[]string{"--as", "实况图"}, "[grid]\n<a href=\"http", "</a>\n[/grid]\n", "width=\"300\" height=\"400\"", 2},
		{[]string{"--as", "image", "--layout", "carousel", "--size", "420", "--link", "post"}, "[grid mode=carousel]\n<a href=\"https://linux.do/t/3033290\">", "[/grid]\n", "width=\"420\" height=\"560\"", 2},
		{[]string{"--as", "image", "--only", "1"}, "<a href", "</a>\n", "<picture>", 1},
		{[]string{"--as", "image", "--layout", "none", "--link", "https://linux.do/t/topic/1"}, "<a href=\"https://linux.do/t/topic/1\">", "</a>\n", "<picture>", 2},
		{[]string{"--as", "小程序"}, "<iframe", "</iframe>\n", "embed_mode=true&hb=0000", 2},
		{[]string{"--as", "链接"}, "【[甲]】\n```", "打开红包。\n", "[红包页](", 2},
		{[]string{"--as", "链接口令", "--link", "post"}, "【[甲]】\n```", "即可领取。\n", "[红包站](https://linux.do/t/3033290)", 2},
	} {
		got := export(c.args...)
		if !strings.HasPrefix(got, c.start) || !strings.HasSuffix(got, c.end) || strings.Count(got, c.has) != c.n {
			t.Errorf("%v:\n%s", c.args, got)
		}
		if strings.Contains(got, "口令：") != (c.args[1] == "链接口令") {
			t.Errorf("%v: 口令\n%s", c.args, got)
		}
	}

	path := filepath.Join(t.TempDir(), "a.txt")
	if _, err := runCmd(t, "send", "export", b.ID, "--out", path); err != nil {
		t.Fatal(err)
	}
	if raw, _ := os.ReadFile(path); string(raw) != one+"\n"+two+"\n" {
		t.Errorf("%q", raw)
	}
	for want, args := range map[string][]string{
		"已经有了":     {"--out", path},
		"没有":       {"--as", "gif"},
		"--size 只": {"--as", "image", "--size", "500"},
		"--size 不": {"--size", "360"},
		"--link 只": {"--as", "链接", "--link", "https://a.example"},
		"选一个":      {"--copy", "--out", "b.txt"},
		"只有 2 个":   {"--only", "3-4"},
		"1-20":     {"--only", "x"},
	} {
		if _, err := runCmd(t, append([]string{"send", "export", b.ID}, args...)...); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%v: %v", args, err)
		}
	}
	if len(f.made) != 2 {
		t.Error(f.made)
	}
}

// A hundred is what a file may hold.
func TestSendHundred(t *testing.T) {
	f, _ := newSendSite(t)
	sendLimits(t, "[send.\"🐟\"]\nbatch = 100\ndaily = 100\n")
	rows := "标题,总额,份数\n" + strings.Repeat("一百个,1,1\n", 100)
	out, err := runCmd(t, "send", "--file", table(t, rows), "--yes")
	if err != nil || len(f.open) != 100 || !strings.Contains(out, "开放 100") {
		t.Fatalf("%v, %d open", err, len(f.open))
	}
	all, err := batches()
	if err != nil {
		t.Fatal(err)
	}
	links := func(as string) (got []string) {
		path := filepath.Join(t.TempDir(), "a")
		if out, err := runCmd(t, "send", "export", all[0].ID, "--as", as, "--out", path); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		raw, _ := os.ReadFile(path)
		return strings.Split(string(raw), "\n")
	}
	for as, reads := range map[string]int{"实况图": 1, "表格": 100} {
		f.reads = 0
		lines, at := links(as), 0
		for _, l := range lines { // every one, in the order sent
			if at < 100 && strings.Contains(l, strings.TrimPrefix(packetLink(all[0].Rows[at].ID), lafish.Origin()+"/🧧/")) {
				at++
			}
		}
		if at != 100 || f.reads != reads {
			t.Errorf("%s: %d in order, %d reads", as, at, f.reads)
		}
	}
	if _, err := runCmd(t, "send", "--file", table(t, rows+"多一个,1,1\n"), "--check"); err == nil {
		t.Error("took 101")
	}
}

// --mode and --interval mean something else in other commands.
func TestSendHelpSaysItsOwn(t *testing.T) {
	for _, args := range [][]string{{"send", "--help"}, {"send", "resume", "--help"}} {
		out, err := runCmd(t, args...)
		if err != nil || !strings.Contains(out, sendModeUsage) || !strings.Contains(out, sendPauseUsage) {
			t.Errorf("%v: %v\n%s", args, err, out)
		}
	}
}
