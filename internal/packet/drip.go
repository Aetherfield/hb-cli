package packet

import (
	"errors"
	"fmt"
	"maps"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// Drip is the funding of a 红包 sent from a Drip wallet (雨额); Merchant is LDC
// from the sender's own Credit app there too.
const Drip = "drip"

// dripChecks are the 人机验证 Drip knows. Which are on is the site's to say.
var dripChecks = []string{"cap", "altcha", "drip", "turnstile", "hcaptcha", "recaptcha", "geetest", "prosopo", "friendly", "yandex", "mtcaptcha", "tencent"}

// dripLinkRe is what a sender may choose for the end of a link, but for the
// words the site keeps to itself.
var (
	dripLinkRe    = regexp.MustCompile(`^[a-z0-9]{4,16}$`)
	dripLinkTaken = []string{"open", "ready", "fill", "try"}
)

// dripOnly are the settings lafish does not have, or hb does not send there.
var dripOnly = []Field{
	{"spread", []string{"上下浮动"}, "1–100，单位 %", "", "分法是「上下浮动」时必填：每份都在平均数的 ±这么多以内"},
	{"hint", []string{"口令提示"}, "最多 100 个字", "", "有口令才能写"},
	{"min_level", []string{"最低等级"}, "0–4", "0", "这个 LINUX DO 信任等级以上才能领"},
	{"open_at", []string{"定时开放", "开抢时间"}, "2026-12-25 20:00，最晚 7 天后", "马上", "按这台电脑的时区"},
	{"cover", []string{"封面"}, "朱红 | 酒红 | 暗金 | 夜蓝 | 石墨 | 彩雨", "朱红", "石墨要 Pro 卡，彩雨要 Max 卡"},
	{"link", []string{"自选链接"}, "4–16 个小写字母或数字", "站点随机给", "红包链接 /r/ 后面那一段；哪档卡能用由站点定"},
}

// DripFields are all of Drip's settings, in the order they are listed.
var DripFields = []Field{
	{"title", []string{"标题"}, "最多 40 个字", "", "必填"},
	{"topic", []string{"帖子", "关联帖子"}, "linux.do 帖子链接", "", ""},
	{"source", []string{"来源"}, "雨额 | LDC | 积分:名称", "雨额", "LDC 是你在 Drip 配好的商户直发，积分是用你存在 Drip 的密钥直发（名称看 hb drip points）；这两种要用网页登录的 cookie，令牌只能发雨额"},
	{"mode", []string{"玩法"}, "拼手气 | 均分", "拼手气", "均分除不尽时，多出来的几分钱给前面几份"},
	{"amount", []string{"总额", "金额"}, "最多两位小数", "", "必填"},
	{"count", []string{"份数", "名额"}, "1–1000", "", "必填"},
	{"split", []string{"分法"}, "二倍均值 | 上下浮动 | 随机切", "二倍均值", "只用于拼手气"},
	dripOnly[0],
	{"passwords", []string{"口令"}, "1–32 个，每个 6–32 个字，用空格隔开", "", "不写就是直接领，谁都能领"},
	dripOnly[1],
	dripOnly[2],
	{"levels", []string{"等级"}, "从某一级一直到 4，比如 2 3 4", "不限", "和最低等级写一个就行；Drip 只能限制最低等级"},
	{"tokens", []string{"允许令牌领"}, "是 | 否", "是", ""},
	{"human", []string{"人机验证"}, "不要，或者 " + strings.Join(dripChecks, " ") + " 里的几个，用空格隔开", "不要", "只管网页上领的；drip 是拖水滴。现在能写哪些看 hb drip checks"},
	dripOnly[3],
	{"deadline", []string{"截止"}, "1h | 6h | 24h | 3d | 7d", "24h", "从开抢算起，没抢完的退回"},
	dripOnly[4],
	dripOnly[5],
	{"square", []string{"广场"}, "是 | 否", "否", ""},
}

// foreign refuses the settings of another site: nobody should think that one
// was used. why says more of some.
func (b *builder) foreign(theirs []Field, why map[string]string, otherwise string) {
	for _, f := range theirs {
		if l, ok := b.v[f.ID].([]any); ok && len(l) == 0 || !ok && !b.has(f.ID) {
			continue
		}
		if s := why[f.ID]; s != "" {
			b.wrong(f.ID, "%s", s)
		} else {
			b.wrong(f.ID, "%s", otherwise)
		}
	}
}

// BuildDrip makes a 红包 for Drip of the same settings Build reads, or says
// everything wrong with them.
func BuildDrip(line int, v Values, now time.Time) (Packet, error) {
	b := &builder{v: v, now: now, fields: map[string]Field{}}
	var not []Field
	for _, f := range DripFields {
		b.fields[f.ID] = f
	}
	for _, f := range Fields {
		if _, ok := b.fields[f.ID]; !ok {
			not = append(not, f)
		}
	}
	b.foreign(not, nil, "Drip 没有，去掉才能发")

	p := Packet{Line: line, Title: strings.TrimSpace(b.text("title")), body: map[string]any{}}
	switch {
	case p.Title == "":
		b.wrong("title", "没有写")
	case utf8.RuneCountInString(p.Title) > 40:
		b.wrong("title", "最多 40 个字")
	case strings.ContainsFunc(p.Title, unicode.IsControl):
		b.wrong("title", "只能写一行")
	}
	p.body["title"] = p.Title
	if t := b.topic(); t != "" { // …/t/<topic>/<post>
		u, _ := url.Parse(t)
		id, err := strconv.ParseInt(path.Base(path.Dir(u.Path)), 10, 64)
		if err != nil || id <= 0 || id >= 1<<53 {
			b.wrong("topic", "不是 linux.do 的帖子链接")
		}
		p.body["topicId"] = id
	}
	kind, name, points := strings.Cut(strings.ReplaceAll(strings.TrimSpace(b.text("source")), "：", ":"), ":")
	if k := strings.ToLower(strings.TrimSpace(kind)); points && (k == "积分" || k == Points) {
		p.Funding, p.Points = Points, strings.TrimSpace(name)
		if p.Points == "" {
			b.wrong("source", "要写是哪种积分，比如 积分:D币")
		}
		p.body["currency"] = Points
	} else if p.Funding = b.pick("source", "雨额="+Drip, "💧="+Drip, "ldc="+Merchant); p.Funding == Merchant {
		p.body["currency"] = "ldc"
	}
	if cover := b.pick("cover", "朱红=red", "酒红=wine", "暗金=gold", "夜蓝=night", "石墨=steel", "彩雨=rain"); cover != "red" {
		p.body["cover"] = cover
		p.Notes = append(p.Notes, "封面"+strings.TrimSpace(b.text("cover")))
	}
	if link := strings.TrimSpace(b.text("link")); link != "" {
		if !dripLinkRe.MatchString(link) || slices.Contains(dripLinkTaken, link) {
			b.wrong("link", "只能写 4–16 个小写字母或数字，也不能是 %s", strings.Join(dripLinkTaken, "、"))
		}
		p.body["link"] = link
		p.Notes = append(p.Notes, "链接 /r/"+clip(link))
	}

	kind = b.pick("mode", "拼手气=lucky", "均分=equal", "固定均分=equal", "random=lucky", "fixed=equal")
	p.Mode = map[string]string{"lucky": "random", "equal": "fixed"}[kind]
	b.only("拼手气", kind == "lucky", "split", "spread")
	b.pool(&p)
	if p.Total > 1_000_000_00 {
		b.wrong("amount", "一个红包最多 1000000")
	}
	p.body["kind"], p.body["total"], p.body["count"] = kind, p.Total.String(), p.Count
	if kind == "lucky" {
		rule := b.pick("split", "二倍均值=double", "上下浮动=band", "上下限=band", "随机切=cut")
		p.body["rule"] = rule
		b.only("分法是上下浮动的红包", rule == "band", "spread")
		if rule == "band" {
			p.body["spread"] = b.number("spread", 1, 100)
		}
	}

	b.dripTaking(&p)
	b.dripTimes(&p)
	return p, errors.Join(b.bad...)
}

// DripPasswords says what is wrong with these 口令.
func DripPasswords(passwords []string) error {
	b := &builder{}
	b.dripPasswords(passwords)
	return errors.Join(b.bad...)
}

func (b *builder) dripPasswords(passwords []string) {
	var same []string // as the site compares them
	for i, s := range passwords {
		s = norm.NFKC.String(strings.TrimSpace(s))
		if n := utf8.RuneCountInString(s); n < 6 || n > 32 {
			b.wrong("passwords", "第 %d 个写得不对：要 6–32 个字", i+1)
		} else if slices.Contains(same, s) {
			b.wrong("passwords", "有重复的")
		}
		same = append(same, s)
	}
	if len(passwords) > 32 {
		b.wrong("passwords", "最多 32 个")
	}
}

func (b *builder) dripTaking(p *Packet) {
	passwords := b.list("passwords")
	b.dripPasswords(passwords)
	p.Open = len(passwords) == 0
	b.only("口令红包", !p.Open, "hint")
	if !p.Open {
		p.body["passwords"] = passwords
		if hint := strings.TrimSpace(b.long("hint", 100)); hint != "" {
			p.body["hint"] = hint
		}
	}

	least := 0
	if b.has("min_level") {
		least = b.number("min_level", 0, 4)
	}
	if levels := b.list("levels"); len(levels) > 0 {
		var ns []int
		for _, s := range levels {
			n, err := strconv.Atoi(strings.TrimPrefix(strings.ToLower(s), "lv"))
			if err != nil || n < 0 || n > 4 {
				b.wrong("levels", "只能写 0 到 4，用空格隔开")
				return
			}
			ns = append(ns, n)
		}
		slices.Sort(ns)
		ns = slices.Compact(ns)
		switch {
		case ns[len(ns)-1] != 4 || len(ns) != 5-ns[0]:
			b.wrong("levels", "Drip 只能限制最低等级，要从某一级一直写到 4，比如 2 3 4")
		case b.has("min_level") && least != ns[0]:
			b.wrong("levels", "和最低等级（%d）对不上，写一个就行", least)
		}
		least = ns[0]
	}
	if least > 0 {
		p.body["minLevel"] = least
		p.Notes = append(p.Notes, fmt.Sprintf("Lv%d 以上", least))
	}
	if !b.yes("tokens", true) {
		p.body["tokensOk"] = false
		p.Notes = append(p.Notes, "不让令牌领")
	}
	checks := b.list("human")
	if len(checks) == 1 && slices.Contains([]string{"-", "不要", "否", "关", "false", "no"}, strings.ToLower(checks[0])) {
		checks = nil
	}
	for i, c := range checks {
		if checks[i] = strings.ToLower(c); !slices.Contains(dripChecks, checks[i]) {
			b.wrong("human", "没有「%s」这种，能写的有 %s", clip(c), strings.Join(dripChecks, " "))
		}
	}
	if len(checks) > 0 {
		p.body["checks"] = checks
		p.Notes = append(p.Notes, "人机验证")
	}
	if p.Square = b.yes("square", false); p.Square {
		p.body["public"] = true
	}
}

func (b *builder) dripTimes(p *Packet) {
	s := strings.TrimSpace(b.text("deadline"))
	if s == "" {
		s = "24h"
	}
	n, unit, ok := span(s)
	hours := n * unitSeconds[unit] / 3600
	if !ok || n*unitSeconds[unit]%3600 != 0 || !slices.Contains([]int{1, 6, 24, 72, 168}, hours) {
		b.wrong("deadline", "只能写 %s", b.field("deadline").Values)
	}
	p.body["ttlHours"] = hours
	p.Ends = fmt.Sprintf("开抢后 %d %s", n, unitNames[unit])

	if !b.has("open_at") {
		return
	}
	t, ok := moment(strings.TrimSpace(b.text("open_at")))
	switch {
	case !ok:
		b.wrong("open_at", "写得不对，要像 2026-12-25 20:00")
	case !t.After(b.now):
		b.wrong("open_at", "已经过去了")
	case t.After(b.now.Add(7 * 24 * time.Hour)):
		b.wrong("open_at", "最晚 7 天后")
	}
	p.body["openAt"] = t.UTC().Format("2006-01-02T15:04:05.000Z")
	p.Notes = append(p.Notes, t.Local().Format("01-02 15:04")+" 开抢")
}

// DripBody is what Drip is asked to send, but for the request's own ID.
// points is the ID of the 三方积分 that p.Points names, if any.
func (p Packet) DripBody(points string) map[string]any {
	body := maps.Clone(p.body)
	if p.Funding == Points {
		body["points"] = points
	}
	return body
}
