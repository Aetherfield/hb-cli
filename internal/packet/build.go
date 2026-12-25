package packet

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"hb/internal/ldc"
)

// Where a 红包's money comes from, in lafish's words.
const (
	Fish     = "balance"
	Merchant = "merchant"
	Points   = "points"
)

// Packet is a 红包 ready to be made, but for what only the account knows: its
// merchant, and which 三方积分 a name is.
type Packet struct {
	Line    int
	Title   string
	Funding string // Fish | Merchant | Points
	Points  string // the 三方积分 as written: a name, or its ID
	Mode    string // fixed | random | custom | timed_draw
	Total   ldc.Amount
	Count   int
	Amounts []ldc.Amount
	Open    bool // no 口令: anyone in range takes it with a click
	Square  bool
	Ends    string // in words
	Notes   []string

	body map[string]any
}

// System is a 三方积分 the account has a key for.
type System struct {
	ID, Name, Unit string
	Step           int64 // smallest amount, in hundredths
}

// Body is what lafish is asked to create.
func (p Packet) Body(merchantID string, system *System) map[string]any {
	b := map[string]any{}
	for k, v := range p.body {
		b[k] = v
	}
	switch p.Funding {
	case Fish:
		b["funding"], b["merchantId"] = Fish, ""
	case Points:
		b["funding"], b["merchantId"], b["pointsSystemId"] = Points, "", system.ID
	default:
		b["merchantId"] = merchantID
	}
	return b
}

// Has tells whether a setting of lafish's is in it.
func (p Packet) Has(key string) bool { return p.body[key] != nil }

// Digest names a body, to tell whether a file still says what it said.
func Digest(body map[string]any) string {
	raw, _ := json.Marshal(body) // map keys come out sorted
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// StepProblem is what a 三方积分's smallest unit has against the amounts.
func (p Packet) StepProblem(s System) error {
	if s.Step <= 1 {
		return nil
	}
	least := ldc.Amount(s.Step).String() + " " + s.Unit
	total, step, n := int64(p.Total), s.Step, int64(p.Count)
	switch p.Mode {
	case "custom":
		for _, a := range p.Amounts {
			if int64(a)%step != 0 {
				return fmt.Errorf("每一份都要是 %s 的整数倍", least)
			}
		}
	case "fixed":
		if total%(n*step) != 0 {
			return fmt.Errorf("总额要能平分成 %d 份，每份是 %s 的整数倍", n, least)
		}
	default:
		if total%step != 0 {
			return fmt.Errorf("总额要是 %s 的整数倍", least)
		}
		if total/step < n {
			return fmt.Errorf("总额不够，每份至少 %s", least)
		}
	}
	return nil
}

// builder collects what is wrong, field by field, so that all of it is said
// at once.
type builder struct {
	v      Values
	now    time.Time
	fields map[string]Field // the site's own words for a setting; byName's otherwise
	bad    []error
}

func (b *builder) field(id string) Field {
	if f, ok := b.fields[id]; ok {
		return f
	}
	return byName[id]
}

func (b *builder) wrong(id, format string, a ...any) {
	f := b.field(id)
	b.bad = append(b.bad, fmt.Errorf("「%s」%s", f.Name(), fmt.Sprintf(format, a...)))
}

// text is a setting as text; "" when it is not set. "-" in a table takes the
// template's away.
func (b *builder) text(id string) string {
	switch x := b.v[id].(type) {
	case nil:
		return ""
	case string:
		if strings.TrimSpace(x) == "-" {
			return ""
		}
		return x
	case json.Number:
		return x.String()
	case int64:
		return strconv.FormatInt(x, 10)
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(x)
	case time.Time:
		return x.Format(time.RFC3339)
	case fmt.Stringer: // TOML's dates with no zone
		return strings.Replace(x.String(), "T", " ", 1)
	}
	b.wrong(id, "写得不对")
	return ""
}

func (b *builder) has(id string) bool { return strings.TrimSpace(b.text(id)) != "" }

// list is a setting of several: a list, or a text of them apart by spaces,
// commas or 、.
func (b *builder) list(id string) []string {
	if l, ok := b.v[id].([]any); ok {
		var out []string
		for _, x := range l {
			one := builder{v: Values{id: x}}
			s := strings.TrimSpace(one.text(id))
			if s == "" || len(one.bad) > 0 {
				b.wrong(id, "里有一项写得不对")
				return nil
			}
			out = append(out, s)
		}
		return out
	}
	if l, ok := b.v[id].([]string); ok {
		return l
	}
	return strings.FieldsFunc(b.text(id), func(r rune) bool {
		return unicode.IsSpace(r) || strings.ContainsRune(",，、;；", r)
	})
}

func (b *builder) yes(id string, otherwise bool) bool {
	switch s := strings.ToLower(strings.TrimSpace(b.text(id))); s {
	case "":
		return otherwise
	case "是", "开", "要", "true", "yes", "y", "1":
		return true
	case "否", "关", "不要", "不", "false", "no", "n", "0":
		return false
	default:
		b.wrong(id, "要写 是 或 否")
		return otherwise
	}
}

// pick reads one of a few choices: "写法=值" pairs, the first the default.
func (b *builder) pick(id string, pairs ...string) string {
	s := strings.ToLower(strings.TrimSpace(b.text(id)))
	for i, p := range pairs {
		say, value, _ := strings.Cut(p, "=")
		if s == "" && i == 0 || s != "" && (s == say || s == value) {
			return value
		}
	}
	b.wrong(id, "只能写 %s", b.field(id).Values)
	_, first, _ := strings.Cut(pairs[0], "=")
	return first
}

func (b *builder) number(id string, least, most int) int {
	n, err := strconv.Atoi(strings.TrimSpace(b.text(id)))
	if err != nil || n < least || n > most {
		b.wrong(id, "要是 %d 到 %d 的整数", least, most)
		return 0
	}
	return n
}

func (b *builder) long(id string, most int) string {
	s := strings.ReplaceAll(b.text(id), "\r\n", "\n")
	if utf8.RuneCountInString(s) > most {
		b.wrong(id, "最多 %d 个字", most)
	}
	return s
}

// only says a setting that does nothing here: better told than ignored.
func (b *builder) only(where string, applies bool, ids ...string) {
	for _, id := range ids {
		if !applies && b.has(id) {
			b.wrong(id, "只用于%s", where)
		}
	}
}

var (
	passwordRe = regexp.MustCompile(`^[\p{Han}A-Za-z0-9]+$`)
	usernameRe = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,60}$`)
	spanRe     = regexp.MustCompile(`^(\d{1,9})\s*(s|秒|m|分|分钟|h|小时|d|天)$`)
	topicRe    = regexp.MustCompile(`^/t/(?:[^/]*[^/\d][^/]*/)?(\d{1,19})(?:/(\d{1,16}))?/?$`)
)

// span reads 30m, 24h or 3d (分钟, 小时, 天).
func span(s string) (n int, unit string, ok bool) {
	m := spanRe.FindStringSubmatch(strings.ToLower(s))
	if m == nil {
		return 0, "", false
	}
	n, _ = strconv.Atoi(m[1])
	unit = map[string]string{"s": "seconds", "秒": "seconds", "m": "minutes", "分": "minutes", "分钟": "minutes", "h": "hours", "小时": "hours", "d": "days", "天": "days"}[m[2]]
	return n, unit, n > 0
}

var (
	unitSeconds = map[string]int{"seconds": 1, "minutes": 60, "hours": 3600, "days": 86400}
	unitNames   = map[string]string{"seconds": "秒", "minutes": "分钟", "hours": "小时", "days": "天"}
)

// moment reads a date and time, in this computer's zone unless it says one.
func moment(s string) (time.Time, bool) {
	for _, f := range []string{"2006-1-2 15:04", "2006-1-2 15:04:05", "2006/1/2 15:04", "2006/1/2 15:04:05"} {
		if t, err := time.ParseInLocation(f, s, time.Local); err == nil {
			return t, true
		}
	}
	t, err := time.Parse(time.RFC3339, s)
	return t, err == nil
}

func (b *builder) people(id string) []any {
	var out []any
	seen := map[string]bool{}
	for _, s := range b.list(id) {
		s = strings.TrimPrefix(s, "@")
		if !usernameRe.MatchString(s) {
			b.wrong(id, "里的「%s」不像 LINUX DO 用户名", clip(s))
			continue
		}
		if k := strings.ToLower(s); !seen[k] {
			seen[k] = true
			out = append(out, map[string]any{"username": s, "linuxDoId": nil})
		}
	}
	if len(out) > 100 {
		b.wrong(id, "最多 100 人")
	}
	return out
}

// Build makes a 红包 of its settings, or says everything wrong with them.
func Build(line int, v Values, now time.Time) (Packet, error) {
	b := &builder{v: v, now: now}
	b.foreign(dripOnly, map[string]string{"open_at": "还没做；可以用 --draft 存成草稿，再到网页上定时"}, "只有 Drip 有，lafish 没有")
	p := Packet{Line: line, Title: strings.TrimSpace(b.text("title")), body: map[string]any{"rewardType": "ldc"}}
	if p.Title == "" {
		b.wrong("title", "没有写")
	} else if utf8.RuneCountInString(p.Title) > 100 {
		b.wrong("title", "最多 100 个字")
	} else if strings.ContainsFunc(p.Title, unicode.IsControl) {
		b.wrong("title", "只能写一行")
	}
	p.body["title"] = p.Title
	p.body["topicUrl"] = b.topic()

	switch s := strings.TrimSpace(b.text("source")); strings.ToLower(s) {
	case "", "🐟", "鱼", "fish", "balance":
		p.Funding = Fish
	case "ldc", "merchant":
		p.Funding = Merchant
	default:
		kind, name, _ := strings.Cut(strings.ReplaceAll(s, "：", ":"), ":")
		if k := strings.ToLower(strings.TrimSpace(kind)); k != "积分" && k != "points" {
			b.wrong("source", "只能写 %s", byName["source"].Values)
			break
		}
		p.Funding, p.Points = Points, strings.TrimSpace(name)
		if p.Points == "" {
			b.wrong("source", "要写是哪种积分，比如 积分:D币")
		}
	}

	b.money(&p)
	b.deadline(&p)
	b.taking(&p)

	p.body["beforeInfo"], p.body["afterClaimInfo"], p.body["afterEndInfo"] = b.long("before", 10000), b.long("after", 10000), b.long("end", 10000)
	quantity := b.pick("quantity", "精确=exact", "模糊=fuzzy")
	p.body["quantityVisibility"] = quantity
	page := strings.TrimSpace(b.text("page"))
	if page != "" {
		if u, err := url.Parse(page); err != nil || u.Scheme != "https" || !strings.Contains(u.Hostname(), ".") || u.User != nil || u.Port() != "" {
			b.wrong("page", "要是 https:// 开头的完整地址，不带端口")
		}
		p.body["pageUrl"] = page
	}
	b.only("有附带网页的红包", page != "", "page_open")
	if b.yes("page_open", false) {
		p.body["pageAutoOpen"] = true
	}
	b.only("🐟红包", p.Funding == Fish, "raise")
	if b.yes("raise", false) {
		if quantity == "fuzzy" {
			b.wrong("raise", "不能和模糊数量一起开")
		}
		p.body["allowRaise"] = true
	}
	b.only(" LDC 红包", p.Funding == Merchant, "convert", "big")
	if b.yes("convert", false) {
		p.body["convertToBalance"] = true
	}
	return p, errors.Join(b.bad...)
}

func (b *builder) topic() string {
	s := strings.TrimSpace(b.text("topic"))
	if s == "" {
		return ""
	}
	u, err := url.Parse(s)
	if err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host == "linux.do" && u.User == nil {
		if m := topicRe.FindStringSubmatch(u.Path); m != nil {
			post := m[2]
			if post == "" {
				post = "1"
			}
			return "https://linux.do/t/" + m[1] + "/" + post
		}
	}
	b.wrong("topic", "不是 linux.do 的帖子链接")
	return ""
}

func (b *builder) money(p *Packet) {
	modes := []string{"拼手气=random", "均分=fixed", "自定义=custom", "限时开奖=timed_draw", "固定均分=fixed", "自定义金额=custom"}
	if !b.has("mode") && len(b.list("amounts")) > 0 {
		p.Mode = "custom"
	} else {
		p.Mode = b.pick("mode", modes...)
	}
	b.only("自定义金额", p.Mode == "custom", "order")
	if p.Mode != "custom" && len(b.list("amounts")) > 0 {
		b.wrong("amounts", "只用于自定义金额")
	}
	b.only("拼手气和限时开奖", p.Mode == "random" || p.Mode == "timed_draw", "split")
	b.only("限时开奖", p.Mode == "timed_draw", "limit", "fill")
	money := map[string]any{"mode": p.Mode}
	p.body["money"] = money
	p.body["allocation"] = "sequential"

	if p.Mode == "custom" {
		var texts []string
		for _, s := range b.list("amounts") {
			a, err := ldc.ParseAmount(s)
			if err != nil {
				b.wrong("amounts", "里的「%s」写得不对，要大于 0，最多两位小数", clip(s))
				continue
			}
			p.Amounts = append(p.Amounts, a)
			p.Total += a
			texts = append(texts, a.String())
		}
		p.Count = len(p.Amounts)
		if len(b.list("amounts")) == 0 {
			b.wrong("amounts", "没有写")
		} else if p.Count > 1000 {
			b.wrong("amounts", "最多 1000 份")
		}
		// a template may leave these to the other rows; here they must agree
		if b.has("amount") {
			if a, err := ldc.ParseAmount(strings.TrimSpace(b.text("amount"))); err != nil || a != p.Total {
				b.wrong("amount", "和每份金额加起来（%s）对不上；自定义可以不写总额", p.Total)
			}
		}
		if b.has("count") && strings.TrimSpace(b.text("count")) != strconv.Itoa(p.Count) {
			b.wrong("count", "和每份金额的个数（%d）对不上；自定义可以不写份数", p.Count)
		}
		money["amounts"] = texts
		p.body["allocation"] = b.pick("order", "顺序=sequential", "随机=random")
	} else {
		b.pool(p)
		money["totalAmount"], money["count"] = p.Total.String(), p.Count
		if p.Total > 0 && p.Count > 0 {
			if int64(p.Total) >= int64(p.Count) && p.Mode == "fixed" && int64(p.Total)%int64(p.Count) != 0 {
				b.wrong("amount", "%s 平分不成 %d 份", p.Total, p.Count)
			}
		}
	}
	if p.Mode == "random" || p.Mode == "timed_draw" {
		p.body["allocation"] = "random"
		money["algorithm"] = b.pick("split", "二倍均值=double_mean_v1", "上下限=bounded_mean_v1")
	}
	if p.Mode == "timed_draw" {
		money["participantLimit"] = nil
		if b.has("limit") {
			money["participantLimit"] = b.number("limit", 1, 1<<31-1)
		}
		money["distributeFullPool"] = b.yes("fill", true)
	}
	if p.Funding == Merchant && p.Count > 0 {
		cap := ldc.Amount(80000)
		if b.yes("big", false) {
			cap = 200000
			p.body["largeShares"] = true
		}
		over := p.Total > cap*ldc.Amount(p.Count)
		for _, a := range p.Amounts {
			over = over || a > cap
		}
		if over {
			id := "amount"
			if p.Mode == "custom" {
				id = "amounts"
			}
			more := "；要发更多，写上 大额=是"
			if cap == 200000 {
				more = ""
			}
			b.wrong(id, "超了，LDC 每份最多 %d%s", int64(cap)/100, more)
		}
	}
}

// pool reads a total and how many share it.
func (b *builder) pool(p *Packet) {
	if !b.has("amount") {
		b.wrong("amount", "没有写")
	} else if a, err := ldc.ParseAmount(strings.TrimSpace(b.text("amount"))); err != nil {
		b.wrong("amount", "写得不对，要大于 0，最多两位小数")
	} else {
		p.Total = a
	}
	if !b.has("count") {
		b.wrong("count", "没有写")
	} else {
		p.Count = b.number("count", 1, 1000)
	}
	if p.Total > 0 && p.Count > 0 && int64(p.Total) < int64(p.Count) {
		b.wrong("amount", "不够分，每份至少 0.01")
	}
}

func (b *builder) deadline(p *Packet) {
	s := strings.TrimSpace(b.text("deadline"))
	if s == "" {
		s = "24h"
	}
	money := p.body["money"].(map[string]any)
	draw := p.Mode == "timed_draw"
	if n, unit, ok := span(s); ok {
		p.Ends = fmt.Sprintf("开放后 %d %s", n, unitNames[unit])
		switch {
		case n*unitSeconds[unit] > 100*366*86400:
			b.wrong("deadline", "太久了")
		case draw: // it counts down to the draw: the site keeps that, not a deadline
			money["countdownSeconds"] = n * unitSeconds[unit]
			p.body["deadline"] = map[string]any{"mode": "duration"}
			return
		case unit == "seconds":
			b.wrong("deadline", "最短一分钟")
		}
		p.body["deadline"] = map[string]any{"mode": "duration", "value": n, "unit": unit}
		return
	}
	t, ok := moment(s)
	if !ok {
		b.wrong("deadline", "写得不对，要像 24h、3d 或 2026-12-25 20:00")
		return
	}
	if !t.After(b.now) {
		b.wrong("deadline", "已经过去了")
	}
	p.Ends = t.Local().Format("2006-01-02 15:04")
	p.body["deadline"] = map[string]any{"mode": "at", "at": t.UTC().Format("2006-01-02T15:04:05.000Z")}
}

func (b *builder) taking(p *Packet) {
	passwords := []string{}
	for _, s := range b.list("passwords") {
		// a wrong 口令 is not repeated: what is shown on a screen is seen
		switch n := utf8.RuneCountInString(s); {
		case n < 6 || n > 32 || !passwordRe.MatchString(s):
			b.wrong("passwords", "第 %d 个写得不对：要 6–32 个汉字、字母或数字", len(passwords)+1)
		case slices.Contains(passwords, s):
			b.wrong("passwords", "有重复的")
		}
		passwords = append(passwords, s)
	}
	if len(passwords) > 32 {
		b.wrong("passwords", "最多 32 个")
	}
	p.Open = len(passwords) == 0
	p.body["passwords"] = passwords
	p.body["participationMode"] = "password"
	if p.Open {
		p.body["participationMode"] = "direct"
	}
	p.Square = b.yes("square", false)
	pageOnly := b.yes("page_only", false)
	if pageOnly {
		if p.Open {
			b.wrong("page_only", "要有口令才能开")
		}
		if !p.Square {
			b.wrong("page_only", "要一起上广场，不然没人找得到")
		}
	}
	p.body["joinSquare"], p.body["forceDedicated"] = p.Square, pageOnly
	if !b.yes("tokens", true) {
		p.body["allowTokens"] = false
	}
	if h := b.pick("human", "不要=", "否=", "false=", "cap=cap", "turnstile=turnstile"); h != "" {
		p.body["humanCheck"], p.body["humanCheckMethod"] = true, h
		p.Notes = append(p.Notes, "人机验证")
	}

	scope := map[string]any{}
	var levels []int
	for _, s := range b.list("levels") {
		n, err := strconv.Atoi(strings.TrimPrefix(strings.ToLower(s), "lv"))
		if err != nil || n < 0 || n > 4 {
			b.wrong("levels", "只能写 0 到 4，用空格隔开")
			break
		}
		if !slices.Contains(levels, n) {
			levels = append(levels, n)
		}
	}
	slices.Sort(levels)
	if len(levels) == 5 {
		b.wrong("levels", "全选就等于所有人，不用写")
	} else if len(levels) > 0 {
		scope["levels"] = levels
		p.Notes = append(p.Notes, "仅限 Lv"+strings.Trim(strings.Join(strings.Fields(fmt.Sprint(levels)), "/"), "[]"))
	}
	if users := b.people("users"); len(users) > 0 {
		scope["users"] = users
		p.Notes = append(p.Notes, fmt.Sprintf("指定 %d 人", len(users)))
	}
	if len(scope) > 0 {
		p.body["scope"] = scope
	}
	if blocked := b.people("blocked"); len(blocked) > 0 {
		p.body["blocked"] = blocked
		p.Notes = append(p.Notes, fmt.Sprintf("黑名单 %d 人", len(blocked)))
	}
}
