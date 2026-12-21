package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"hb/internal/auth"
	"hb/internal/httpx"
	"hb/internal/provider/lafish"
)

// sendOnDevSite makes packets with every setting hb sends, so that the site's
// own rules read each of them, and opens them. The author has a merchant and
// is the 站长; the recipient has 🐟.
func sendOnDevSite(t *testing.T, ok, refused func(*testing.T, string, ...string)) {
	for profile, role := range map[string]string{"author": "author", "fish": "recipient"} {
		if err := auth.Save(profile, devSiteCookie(t, role)); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { flagProfile, flagJSON = "", false })
	refused(t, "cookie", "send", "--title", "a", "--amount", "1", "--count", "1", "--yes")
	sendLimits(t, "[send.\"🐟\"]\nbatch = 20\ndaily = 40\n[send.ldc]\nbatch = 5000\ndaily = 5000\n")
	old := sendPause
	sendPause = 0
	defer func() { sendPause = old }()
	ctx := context.Background()
	l := &lafish.Lafish{HTTP: httpx.New()}
	last := func() *sendBatch {
		t.Helper()
		all, err := batches()
		if err != nil || len(all) == 0 {
			t.Fatal(all, err)
		}
		return all[0]
	}

	tag := lafish.NewRequestID()[:6]
	template := filepath.Join(t.TempDir(), "共用.toml")
	if err := os.WriteFile(template, []byte("关联帖子 = \"https://linux.do/t/topic/3163356/2\"\n领取前说明 = \"\"\"\n第一行\n第二行\"\"\"\n领取后说明 = \"谢谢\"\n结束后说明 = \"没了\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	file := table(t, strings.ReplaceAll("标题,总额,份数,玩法,口令,每份金额,发放顺序,分法,人数上限,发完奖池,大额,只在红包页领,广场,等级,指定的人,黑名单,允许令牌领,人机验证,截止,数量,附带网页,自动打开网页,没有账户改发🐟\n"+
		"拼手气,3,3,,,,,,,,,,,,,,,,,,,,\n"+
		"上下限,3,3,拼手气,发红包甲TAG,,,上下限,,,,是,是,2 3,FullAppRecipient nobody_here,,否,cap,90m,模糊,,,\n"+
		"均分,3,3,均分,发红包乙TAG 发红包丙TAG,,,,,,,,,,,smith_nobody,,turnstile,3d,精确,https://example.com/a,是,是\n"+
		"自定义,,,,,1 2.5 0.01,随机,,,,,,,,,,,,2030-01-01 08:00,,,,\n"+
		"开奖,1700,1,限时开奖,,,,,9,否,是,,是,,,,,,45m,,,,\n"+
		"定点开奖,1,1,限时开奖,发红包丁TAG,,,上下限,,,,,,,,,,,2030-01-01 08:00,,,,\n", "TAG", tag))
	many := []string{"send", "--file", file, "--template", template, "--source", "LDC", "--profile", "author"}
	ok(t, "什么都没有发", append(many[:len(many):len(many)], "--check")...)
	ok(t, "开放 6", append(many[:len(many):len(many)], "--yes")...)

	author, err := loadSession("author", "lafish")
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range last().Rows {
		p, err := l.OwnPacket(ctx, author, r.ID)
		if err != nil || p.Status != "active" || p.Config["beforeInfo"] != "第一行\n第二行" {
			t.Errorf("%s: %+v %v", r.Title, p, err)
			continue
		}
		// each one read back and made again is taken by the site too
		ok(t, "草稿 1", "send", "--from", r.ID, "--deadline", "2h", "--draft", "--profile", "author", "--yes")
		c, err := l.OwnPacket(ctx, author, last().Rows[0].ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, k := range []string{"deadline", "money"} { // the deadline was changed; a draw's is in its money
			delete(p.Config, k)
			delete(c.Config, k)
		}
		a, _ := json.Marshal(p.Config)
		b, _ := json.Marshal(c.Config)
		if !bytes.Equal(a, b) {
			t.Errorf("%s copied:\n%s\n%s", r.Title, a, b)
		}
	}

	all, err := batches()
	if err != nil {
		t.Fatal(err)
	}
	b6 := all[len(all)-1].ID
	for as, want := range map[string][]string{
		"小程序":  {"<iframe", "height=\""},
		"链接":   {"【均分】", "[红包页]("},
		"链接口令": {"口令：发红包乙" + tag, "本红包已关闭首页领取"},
		"实况图":  {"[grid]", "的红包："},
		"网页口令": {"口令：发红包乙" + tag},
		"表格":   {"开奖,1700.00,LDC,1,", "自定义,3.51,LDC,3,"},
	} {
		to := filepath.Join(t.TempDir(), "a")
		ok(t, "导出了 6 个", "send", "export", b6, "--as", as, "--out", to, "--profile", "author")
		raw, _ := os.ReadFile(to)
		for _, w := range want {
			if !strings.Contains(string(raw), w) {
				t.Errorf("%s: no %q in\n%s", as, w, raw)
			}
		}
	}

	fish, err := loadSession("fish", "lafish")
	if err != nil {
		t.Fatal(err)
	}
	before, err := l.Balance(ctx, fish)
	if err != nil {
		t.Fatal(err)
	}
	ok(t, "草稿 1", "send", "--title", "鱼", "--amount", "2", "--count", "2", "--set", "允许加注=是", "--draft", "--profile", "fish", "--yes")
	ok(t, "开放 1", "send", "resume", last().ID, "--profile", "fish", "--yes")
	ok(t, "已经发完", "send", "resume", last().ID, "--profile", "fish", "--yes")
	after, err := l.Balance(ctx, fish)
	if err != nil || before.Account.AvailableMinor-after.Account.AvailableMinor != 200 {
		t.Errorf("🐟 %d -> %d %v", before.Account.AvailableMinor, after.Account.AvailableMinor, err)
	}

	// opened, and the answer lost
	ok(t, "草稿 1", "send", "--title", "断了", "--amount", "1", "--count", "1", "--draft", "--profile", "fish", "--yes")
	b := last()
	r := &b.Rows[0]
	if _, err := l.OpenPacket(ctx, fish, r.ID, r.Version); err != nil {
		t.Fatal(err)
	}
	r.State, r.OpenedAt = sendOpening, time.Now()
	if err := b.save(); err != nil {
		t.Fatal(err)
	}
	ok(t, "开放 1", "send", "resume", b.ID, "--profile", "fish", "--yes")

	// the site opens and makes a thing once, however often it is asked
	if again, err := l.OpenPacket(ctx, fish, r.ID, r.Version); err != nil || again.OpenedAt == "" {
		t.Errorf("opened again: %+v %v", again, err)
	}
	p, err := l.OwnPacket(ctx, fish, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	id := lafish.NewRequestID()
	one, err1 := l.CreatePacket(ctx, fish, id, p.Config)
	two, err2 := l.CreatePacket(ctx, fish, id, p.Config)
	if err1 != nil || err2 != nil || one.ID != two.ID {
		t.Errorf("%v %v %s %s", err1, err2, one.ID, two.ID)
	}
	refused(t, "没有「D币」的密钥", "send", "--title", "a", "--source", "积分:D币", "--amount", "1", "--count", "1", "--check", "--profile", "fish")
}
