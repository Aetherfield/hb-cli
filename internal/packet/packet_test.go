package packet

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"golang.org/x/text/encoding/simplifiedchinese"
)

var now = time.Date(2026, 12, 21, 12, 0, 0, 0, time.Local)

func body(t *testing.T, v Values) map[string]any {
	t.Helper()
	p, err := Build(1, v, now)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(p.Body("m", &System{ID: "s"}))
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	return out
}

func text(x any) string { b, _ := json.Marshal(x); return string(b) }

func TestTheLeastItTakes(t *testing.T) {
	got := text(body(t, Values{"title": "晚上好", "amount": "10", "count": "20"}))
	want := `{"afterClaimInfo":"","afterEndInfo":"","allocation":"random","beforeInfo":"","deadline":{"mode":"duration","unit":"hours","value":24},` +
		`"forceDedicated":false,"funding":"balance","joinSquare":false,"merchantId":"","money":{"algorithm":"double_mean_v1","count":20,"mode":"random","totalAmount":"10.00"},` +
		`"participationMode":"direct","passwords":[],"quantityVisibility":"exact","rewardType":"ldc","title":"晚上好","topicUrl":""}`
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

func TestEverySettingReachesTheBody(t *testing.T) {
	b := body(t, Values{"title": "a", "source": "LDC", "mode": "限时开奖", "amount": "1700", "count": "2", "split": "上下限", "limit": int64(9), "fill": "否", "big": "是",
		"topic": "https://linux.do/t/topic/3163356?u=x", "passwords": "恭喜发财大吉、abcdef", "page_only": true, "square": "是", "levels": "Lv3 2", "users": "@neo，trin", "blocked": []any{"smith"},
		"tokens": "否", "human": "cap", "deadline": "90m", "quantity": "模糊", "page": "https://a.example/x", "page_open": "是", "before": "一\n二", "convert": "是"})
	for k, want := range map[string]string{
		"money":    `{"algorithm":"bounded_mean_v1","count":2,"countdownSeconds":5400,"distributeFullPool":false,"mode":"timed_draw","participantLimit":9,"totalAmount":"1700.00"}`,
		"deadline": `{"mode":"duration"}`, "topicUrl": `"https://linux.do/t/3163356/1"`, "passwords": `["恭喜发财大吉","abcdef"]`,
		"scope": `{"levels":[2,3],"users":[{"linuxDoId":null,"username":"neo"},{"linuxDoId":null,"username":"trin"}]}`, "blocked": `[{"linuxDoId":null,"username":"smith"}]`,
		"allowTokens": `false`, "humanCheck": `true`, "humanCheckMethod": `"cap"`, "forceDedicated": `true`, "joinSquare": `true`, "quantityVisibility": `"fuzzy"`,
		"pageUrl": `"https://a.example/x"`, "pageAutoOpen": `true`, "beforeInfo": `"一\n二"`, "convertToBalance": `true`, "largeShares": `true`, "merchantId": `"m"`, "funding": `null`,
		"allocation": `"random"`, "participationMode": `"password"`,
	} {
		if got := text(b[k]); got != want {
			t.Errorf("%s: got %s, want %s", k, got, want)
		}
	}
	b = body(t, Values{"title": "a", "source": "积分：D币", "amounts": "1 2.5 3", "order": "随机", "deadline": "2026/12/25 8:05"})
	if text(b["money"]) != `{"amounts":["1.00","2.50","3.00"],"mode":"custom"}` || b["allocation"] != "random" || b["funding"] != "points" || b["pointsSystemId"] != "s" {
		t.Errorf("%v", text(b))
	}
	if at := b["deadline"].(map[string]any)["at"].(string); at != time.Date(2026, 12, 25, 8, 5, 0, 0, time.Local).UTC().Format("2006-01-02T15:04:05.000Z") {
		t.Errorf("deadline %s", at)
	}
}

func TestWhatIsWrongIsSaid(t *testing.T) {
	ok := Values{"title": "a", "amount": "10", "count": "5"}
	for _, c := range []struct {
		v    Values
		want string
	}{
		{Values{"title": "-"}, "「标题」没有写"},
		{Values{"title": strings.Repeat("字", 101)}, "最多 100"},
		{Values{"amount": "1.234"}, "「总额」写得不对"},
		{Values{"amount": "0.04"}, "每份至少 0.01"},
		{Values{"mode": "均分", "count": "3"}, "平分不成 3 份"},
		{Values{"count": "1001"}, "「份数」"},
		{Values{"mode": "乱写"}, "「玩法」只能写"},
		{Values{"source": "积分"}, "「来源」要写是哪种积分"},
		{Values{"source": "BTC"}, "「来源」只能写"},
		{Values{"source": "LDC", "amount": "4001"}, "每份最多 800；要发更多"},
		{Values{"source": "LDC", "amount": "10001", "big": "是"}, "每份最多 2000"},
		{Values{"raise": "是", "source": "LDC"}, "「允许加注」只用于🐟"},
		{Values{"raise": "是", "quantity": "模糊"}, "不能和模糊数量"},
		{Values{"convert": "是"}, "只用于 LDC"},
		{Values{"limit": "5"}, "「人数上限」只用于限时开奖"},
		{Values{"amounts": "1 2", "mode": "均分"}, "只用于自定义"},
		{Values{"amounts": "1 2"}, "「总额」和每份金额加起来"},
		{Values{"passwords": "短"}, "第 1 个写得不对"},
		{Values{"passwords": "abcdef abcdef"}, "有重复的"},
		{Values{"page_only": "是", "square": "是"}, "要有口令"},
		{Values{"page_only": "是", "passwords": "abcdef"}, "一起上广场"},
		{Values{"levels": "0 1 2 3 4"}, "全选就等于所有人"},
		{Values{"levels": "5"}, "0 到 4"},
		{Values{"users": "中文名"}, "不像 LINUX DO 用户名"},
		{Values{"deadline": "明天"}, "「截止」写得不对"},
		{Values{"deadline": "2026-12-21 11:59"}, "已经过去了"},
		{Values{"square": "也许"}, "要写 是 或 否"},
		{Values{"page": "http://a.example"}, "https://"},
		{Values{"page_open": "是"}, "只用于有附带网页"},
		{Values{"topic": "https://evil.example/t/1"}, "不是 linux.do"},
		{Values{"open_at": "2030-01-01 08:00"}, "还没做"},
		{Values{"hint": "a"}, "只有 Drip 有"},
	} {
		if _, err := Build(1, ok.Over(c.v), now); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%v: %v, want %q", c.v, err, c.want)
		}
	}
	// a wrong 口令 is not shown
	if _, err := Build(1, ok.Over(Values{"passwords": "se-cret-1"}), now); err == nil || strings.Contains(err.Error(), "cret") {
		t.Error(err)
	}
	// all of it at once
	if _, err := Build(1, Values{"square": "?"}, now); err == nil || strings.Count(err.Error(), "\n") != 3 {
		t.Error(err)
	}
}

func TestTables(t *testing.T) {
	csv := "标题,总额,份数,领取前说明\r\n一,10,20,\r\n\r\n\"二\",5,10,\"第一行\n第二行，有逗号,\"\r\n三,1,1,\r\n"
	gbk, _ := simplifiedchinese.GBK.NewEncoder().Bytes([]byte(csv))
	for name, raw := range map[string][]byte{"utf8": []byte(csv), "bom": append([]byte("\xef\xbb\xbf"), csv...), "gbk": gbk} {
		rows, err := ReadRows("a.CSV", raw)
		if err != nil || len(rows) != 3 || rows[1].Values["before"] != "第一行\n第二行，有逗号," || rows[2].Line != 6 {
			t.Errorf("%s: %v %v", name, rows, err)
		}
		if _, set := rows[0].Values["before"]; set {
			t.Error("an empty cell says nothing")
		}
	}
	for name, raw := range map[string]string{"a.txt": "标题 | 总额\n\n一 | 3\n", "b.txt": "标题\t总额\n\n一\t3", "c.json": `[{"标题":"一","amount":3}]`} {
		rows, err := ReadRows(name, []byte(raw))
		if err != nil || len(rows) != 1 || rows[0].Values["title"] != "一" {
			t.Errorf("%s: %v %v", name, rows, err)
			continue
		}
		if b := (&builder{v: rows[0].Values}); b.text("amount") != "3" {
			t.Errorf("%s: amount %v", name, rows[0].Values)
		}
	}
	for raw, want := range map[string]string{
		"标题,标提\n":                           "没有「标提」",
		"标题,title\n":                        "写了两次",
		"标题,账号\n":                           "--profile",
		"标题\n一,二\n":                         "第 2 行：第 2 列没有列名",
		"标题\n\"一\n":                         "引号没有配对",
		"标题\n":                              "没有红包",
		"PK\x03\x04\x00abc":                 "另存为 CSV",
		"标题\n" + strings.Repeat("a\n", 101): "一次最多发 100 个",
	} {
		if _, err := ReadRows("a.csv", []byte(raw)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%.20q: %v, want %q", raw, err, want)
		}
	}
}

func TestTemplatesTakeChineseNames(t *testing.T) {
	v, err := ReadTemplate([]byte("# 说明\n来源 = \"🐟\"\n截止=\"3d\"\n广场 = false\n等级 = [2, 3]\n\"份数\" = 5\namount = 2.5\n领取后说明 = \"\"\"\n谢谢 = 参与\n再见 = 明天\"\"\"\n标题 = \"好\"\n"))
	if err != nil {
		t.Fatal(err)
	}
	b := body(t, v)
	if b["afterClaimInfo"] != "谢谢 = 参与\n再见 = 明天" || b["title"] != "好" || text(b["scope"]) != `{"levels":[2,3]}` || text(b["money"].(map[string]any)["totalAmount"]) != `"2.50"` {
		t.Errorf("%s", text(b))
	}
	for raw, want := range map[string]string{"来源 = 🐟\n": "第 1 行", "没有的 = 1\n": "没有「没有的」", "模板 = \"a\"\n": "不能再写模板"} {
		if _, err := ReadTemplate([]byte(raw)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v", raw, err)
		}
	}
	// the row's word is the last, and - takes the template's away
	if b := body(t, v.Over(Values{"after": "-", "levels": "-", "title": "二"})); b["afterClaimInfo"] != "" || b["scope"] != nil || b["title"] != "二" {
		t.Errorf("%s", text(b))
	}
}

// What a packet was made with, read back and made again, is the same packet.
func TestFromIsTheSameAgain(t *testing.T) {
	for _, v := range []Values{
		{"title": "a", "amount": "10", "count": "20"},
		{"title": "a", "source": "LDC", "mode": "限时开奖", "amount": "17", "count": "2", "split": "上下限", "limit": "9", "fill": "否", "big": "是", "deadline": "3h", "convert": "是", "users": "neo", "blocked": "x y"},
		{"title": "a", "source": "积分:abc", "amounts": "1 2", "order": "随机", "topic": "https://linux.do/t/5/6", "passwords": "abcdef 恭喜发财大吉", "page_only": "是", "square": "是", "levels": "1 2",
			"tokens": "否", "human": "turnstile", "quantity": "模糊", "page": "https://a.example", "page_open": "是", "before": "1", "after": "2", "end": "3", "deadline": "2d"},
		{"title": "a", "mode": "均分", "amount": "10", "count": "20", "raise": "是", "deadline": "30m"},
	} {
		first := body(t, v)
		if first["funding"] == "points" {
			first["points"] = map[string]any{"name": "D币"} // the server writes its own beside it
		}
		first["money"].(map[string]any)["maxEach"] = "800.00"
		again, left, err := From(first)
		if err != nil || len(left) != 0 {
			t.Fatal(left, err)
		}
		// and through a template, which keeps all but the 口令
		kept, err := ReadTemplate(WriteTemplate(again))
		if err != nil {
			t.Fatalf("%v\n%s", err, WriteTemplate(again))
		}
		if again["passwords"] != nil {
			kept["passwords"] = again["passwords"]
		}
		delete(first, "points")
		delete(first["money"].(map[string]any), "maxEach")
		if first["pointsSystemId"] != nil && again["source"] != "积分:s" {
			t.Error(again["source"])
		}
		for _, w := range []Values{again, kept} {
			if got, want := text(body(t, w)), text(first); got != want {
				t.Errorf("got  %s\nwant %s", got, want)
			}
		}
	}
	if _, _, err := From(map[string]any{"money": map[string]any{"mode": "code"}}); err == nil {
		t.Error("a 代码判定 packet cannot be copied yet")
	}
	if _, left, _ := From(map[string]any{"money": map[string]any{"mode": "random"}, "deadline": map[string]any{"mode": "at", "at": "2026-01-01T00:00:00Z"}}); len(left) != 1 {
		t.Error("a date is not copied, and that is said")
	}
}

func TestPointsStep(t *testing.T) {
	s := System{Unit: "D币", Step: 100}
	for _, c := range []struct {
		v    Values
		want string
	}{
		{Values{"amount": "10", "count": "3"}, ""},
		{Values{"amount": "10.5", "count": "3"}, "整数倍"},
		{Values{"amount": "2", "count": "3"}, "每份至少 1.00 D币"},
		{Values{"mode": "均分", "amount": "10", "count": "4"}, "平分成 4 份"},
		{Values{"amounts": "1 1.5"}, "每一份"},
	} {
		p, err := Build(1, c.v.Over(Values{"title": "a", "source": "积分:D币"}), now)
		if err != nil {
			t.Fatal(err)
		}
		if err := p.StepProblem(s); (c.want == "") != (err == nil) || err != nil && !strings.Contains(err.Error(), c.want) {
			t.Errorf("%v: %v", c.v, err)
		}
	}
}

// The table and the template in the README are ones hb takes.
func TestReadmeExamples(t *testing.T) {
	raw, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	readme := strings.ReplaceAll(string(raw), "\r\n", "\n")
	block := func(from string) []byte {
		_, s, _ := strings.Cut(readme, from)
		s, _, ok := strings.Cut(s, "  ```")
		if !ok {
			t.Fatalf("no %q in the README", from)
		}
		return []byte(strings.ReplaceAll("\n"+s, "\n  ", "\n")[1:])
	}
	common, err := ReadTemplate(block("写进模板：\n\n  ```toml\n"))
	if err != nil {
		t.Fatal(err)
	}
	rows, err := ReadRows("a.csv", block("  ```csv\n"))
	if err != nil || len(rows) != 2 {
		t.Fatal(rows, err)
	}
	for _, r := range rows {
		p, err := Build(r.Line, common.Over(r.Values), time.Now())
		if err != nil || !p.Square || p.Funding != Fish {
			t.Errorf("%+v %v", p, err)
		}
	}
}
