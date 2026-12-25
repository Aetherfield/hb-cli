// Package packet turns what a person writes about a 红包 (a table row, a
// template, options) into the body lafish creates one from, and says what is
// wrong with it before anything is sent. It talks to nobody.
package packet

import (
	"fmt"
	"slices"
	"strings"
)

// Field is one setting of a 红包. ID is its name in JSON and on the command
// line; Names are what else it may be called, the first being how it is shown.
type Field struct {
	ID      string
	Names   []string
	Values  string // what it takes
	Default string
	Note    string
}

// Name is the field as people see it.
func (f Field) Name() string { return f.Names[0] }

// Fields are all of lafish's settings, in the order they are listed. DripFields
// are Drip's; a name means the same on both, and what only one of them has is
// refused by the other's Build.
var Fields = []Field{
	{"title", []string{"标题"}, "最多 100 个字", "", "必填"},
	{"topic", []string{"帖子", "关联帖子"}, "linux.do 帖子链接", "", ""},
	{"source", []string{"来源"}, "🐟 | LDC | 积分:名称", "🐟", "LDC 是你在 lafish 配好的商户直发；积分要先在网页上填过密钥"},
	{"mode", []string{"玩法"}, "拼手气 | 均分 | 自定义 | 限时开奖", "拼手气", "写了每份金额就是自定义"},
	{"amount", []string{"总额", "金额"}, "最多两位小数", "", "自定义以外必填"},
	{"count", []string{"份数", "名额"}, "1–1000", "", "自定义以外必填；限时开奖是中奖名额"},
	{"amounts", []string{"每份金额"}, "用空格隔开，比如 1 2 5", "", "只用于自定义"},
	{"order", []string{"发放顺序"}, "顺序 | 随机", "顺序", "只用于自定义"},
	{"split", []string{"分法"}, "二倍均值 | 上下限", "二倍均值", "只用于拼手气和限时开奖，和网页上的两种算法一样"},
	{"limit", []string{"人数上限", "报名上限"}, "正整数", "不限", "只用于限时开奖"},
	{"fill", []string{"发完奖池"}, "是 | 否", "是", "只用于限时开奖：人数不足时也把奖池发完"},
	{"big", []string{"大额"}, "是 | 否", "否", "只用于 LDC：单份上限从 800 提到 2000"},
	{"passwords", []string{"口令"}, "1–32 个，每个 6–32 个汉字、字母或数字，用空格隔开", "", "不写就是直接领，谁都能领"},
	{"page_only", []string{"只在红包页领"}, "是 | 否", "否", "首页输口令领不到；要有口令，并且上广场"},
	{"levels", []string{"等级"}, "0–4，比如 2 3 4", "不限", "和指定的人满足一项就能领"},
	{"users", []string{"指定的人"}, "LINUX DO 用户名，最多 100 个", "不限", ""},
	{"blocked", []string{"黑名单"}, "LINUX DO 用户名，最多 100 个", "", ""},
	{"tokens", []string{"允许令牌领"}, "是 | 否", "是", ""},
	{"human", []string{"人机验证"}, "不要 | cap | turnstile", "不要", ""},
	{"deadline", []string{"截止"}, "30m、24h、3d，或 2026-12-25 20:00", "24h", "限时开奖就是最晚开奖时间；具体时间按这台电脑的时区"},
	{"square", []string{"广场"}, "是 | 否", "否", ""},
	{"quantity", []string{"数量"}, "精确 | 模糊", "精确", "模糊就不显示还剩几份"},
	{"page", []string{"附带网页"}, "https 地址", "", ""},
	{"page_open", []string{"自动打开网页"}, "是 | 否", "否", ""},
	{"before", []string{"领取前说明"}, "最多 10000 个字", "", ""},
	{"after", []string{"领取后说明"}, "最多 10000 个字", "", ""},
	{"end", []string{"结束后说明"}, "最多 10000 个字", "", ""},
	{"raise", []string{"允许加注"}, "是 | 否", "否", "只用于🐟，数量要精确"},
	{"convert", []string{"没有账户改发🐟"}, "是 | 否", "否", "只用于 LDC：对方没有 Credit 账户时发到对方的🐟额"},
}

// TemplateField is the table column naming the row's own template file.
const TemplateField = "template"

var byName = func() map[string]Field {
	m := map[string]Field{}
	for _, f := range slices.Concat([]Field{{ID: TemplateField, Names: []string{"模板"}}}, Fields, dripOnly) {
		m[f.ID] = f
		for _, n := range f.Names {
			m[strings.ToLower(n)] = f
		}
	}
	return m
}()

// notYet are settings lafish has and hb does not send yet.
var notYet = map[string]string{
	"账号": "一个文件里用好几个账号还没做，先用 --profile 一个号一个号发", "account": "一个文件里用好几个账号还没做，先用 --profile 一个号一个号发",
	"判定器": "代码判定红包还没做，请在网页上发", "judge": "代码判定红包还没做，请在网页上发",
}

// Lookup finds a field by any of its names.
func Lookup(name string) (Field, error) {
	key := strings.ToLower(strings.TrimSpace(name))
	if f, ok := byName[key]; ok {
		return f, nil
	}
	if why, ok := notYet[key]; ok {
		return Field{}, fmt.Errorf("「%s」：%s", clip(name), why)
	}
	return Field{}, fmt.Errorf("没有「%s」这个参数，用 hb send fields 看有哪些", clip(name))
}

// clip keeps a stray cell from flooding, or steering, the terminal.
func clip(s string) string {
	r := []rune(strings.Map(func(r rune) rune {
		if r < ' ' || r >= 0x7f && r < 0xa0 {
			return ' '
		}
		return r
	}, strings.TrimSpace(s)))
	if len(r) > 30 {
		return string(r[:30]) + "…"
	}
	return string(r)
}

// Values are settings as written, by field ID: a string from a table or an
// option, or what TOML and JSON have (bool, number, list).
type Values map[string]any

// Set reads one "名字=值" option into v.
func (v Values) Set(pair string) error {
	name, value, ok := strings.Cut(pair, "=")
	if !ok {
		return fmt.Errorf("--set 要写成 名字=值，比如 --set 广场=是")
	}
	f, err := Lookup(name)
	if err != nil {
		return err
	}
	if f.ID == TemplateField {
		return fmt.Errorf("模板用 --template")
	}
	v[f.ID] = value
	return nil
}

// Over is v with what top says on it.
func (v Values) Over(top Values) Values {
	out := Values{}
	for k, x := range v {
		out[k] = x
	}
	for k, x := range top {
		out[k] = x
	}
	return out
}
