// Package share writes what lafish's 分享 copies, byte for byte: links, the
// 社区小程序 and the 红包实况图. testdata holds the site's own answers.
package share

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"slices"
	"strings"

	"hb/internal/ecoji"
)

// ForumPost is the site's own post on LINUX DO, where a link may lead
// instead of the 红包.
const ForumPost = "https://linux.do/t/3033290"

const miniApp = "https://linux.do/apps/01a19ba5-b9d2-766f-9fb9-b7eddc10e0c7"

// Widths are the sizes the site offers for the 实况图; its height is 4:3.
var Widths = []int{300, 360, 420}

// Packet is the public read of a 红包, what sharing it needs.
type Packet struct {
	ID            string `json:"id"`
	Title         string `json:"title"`
	Status        string `json:"status"`
	Participation string `json:"participationMode"` // password | direct | code
	Funding       string `json:"funding"`
	PageOnly      bool   `json:"forceDedicated"`
	BeforeInfo    string `json:"beforeInfo"`
	HumanCheck    bool   `json:"humanCheck"`
	Author        struct {
		Username    string `json:"username"`
		DisplayName string `json:"displayName"`
	} `json:"author"`
	Reward struct {
		Mode        string `json:"mode"`
		Algorithm   string `json:"algorithm"`
		TotalAmount string `json:"totalAmount"`
		Count       int    `json:"count"`
	} `json:"reward"`
	Points *struct {
		Name string `json:"name"`
	} `json:"points"`
	Scope *struct {
		Levels []int             `json:"levels"`
		Users  []json.RawMessage `json:"users"`
	} `json:"scope"`
	Judge *struct {
		Prompt  string   `json:"prompt"`
		Network []string `json:"network"`
	} `json:"judge"`
}

// Read reads the site's public answer about a 红包.
func Read(raw []byte) (p Packet, err error) {
	if err := json.Unmarshal(raw, &p); err != nil {
		return p, err
	}
	if _, err := ecoji.Encode(p.ID); err != nil {
		return p, errors.New("lafish: unexpected answer about the packet")
	}
	if p.Participation == "" {
		p.Participation = "password"
	}
	return p, nil
}

func (p Packet) code() string {
	c, _ := ecoji.Encode(p.ID) // Read checked it
	return c
}

// URL is the 红包's page, its emoji kept.
func (p Packet) URL(origin string) string { return origin + "/🧧/" + p.code() }

// href is an address as it goes into a post: no emoji left in it, which a
// forum client was reported to crash on.
func href(s string) string {
	var b strings.Builder
	for _, c := range []byte(s) {
		if c < 0x21 || c > 0x7e {
			fmt.Fprintf(&b, "%%%02X", c)
		} else {
			b.WriteByte(c)
		}
	}
	return b.String()
}

func (p Packet) verb() string {
	if p.Reward.Mode == "timed_draw" {
		return "报名"
	}
	return "领取"
}

func (p Packet) howTo(result, origin string, post bool) string {
	name, to := "红包页", p.URL(origin)
	if post {
		name, to = "红包站", ForumPost
	}
	return fmt.Sprintf("复制上面这段，粘贴到[%s](%s)的输入框即可%s。", name, href(to), result)
}

// Link is 红包链接: the path in a code block, for the forum.
func (p Packet) Link(origin string, post bool) string {
	s := "【" + p.Title + "】\n```\n/🧧/" + p.code() + "\n```\n" + p.howTo("打开红包", origin, post)
	if p.Judge != nil {
		s += "\n本红包由代码判定，打开后在红包页输入。"
		if p.Judge.Prompt != "" {
			s += "提示：" + p.Judge.Prompt
		}
	}
	return s
}

// LinkPassword is 红包链接与口令.
func (p Packet) LinkPassword(password, origin string, post bool) string {
	s := "【" + p.Title + "】\n```\n/🧧/" + p.code() + "\n口令：" + password + "\n```\n" + p.howTo(p.verb(), origin, post)
	if p.PageOnly {
		s += "\n本红包已关闭首页领取，只输入口令无法" + p.verb() + "。"
	}
	return s
}

// URLPassword is 网页链接与口令.
func (p Packet) URLPassword(password, origin string) string {
	s := "【" + p.Title + "】\n" + p.URL(origin) + "\n口令：" + password
	if p.PageOnly {
		s += "\n本红包已关闭首页领取，请先打开上面的链接再输入口令。"
	}
	return s
}

var attribute = strings.NewReplacer("&", "&amp;", `"`, "&quot;", "<", "&lt;", ">", "&gt;")
var xml = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&apos;")

// Image is 红包实况图, width wide, leading to link.
func (p Packet) Image(origin, link string, width int) string {
	sender := p.Author.DisplayName
	if sender == "" {
		sender = p.Author.Username
	}
	sender = strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if r < 0x20 && r != '\t' && r != '\n' && r != '\r' || r == 0xfffe || r == 0xffff {
			return -1
		}
		return r
	}, sender)), " ")
	if sender == "" {
		sender = "红包作者"
	}
	return fmt.Sprintf("<a href=\"%s\">\n<picture><source type=\"image/svg+xml\" srcset=\"%s 1x\"><img width=\"%d\" height=\"%d\" \nalt=\"%s\"></picture>\n</a>",
		xml.Replace(href(link)), xml.Replace(href(p.URL(origin)+"/🖼️.svg")), width, width/3*4, xml.Replace(sender+"的红包："+p.code()))
}

// Mini is 社区小程序, as tall as the site reckons it.
func (p Packet) Mini() string {
	return fmt.Sprintf(`<iframe src="%s?embed_mode=true&hb=%s" title="%s" width="100%%" height="%d" frameborder="0" loading="lazy" referrerpolicy="no-referrer" allow="fullscreen; clipboard-write" allowfullscreen style="display:block;width:100%%;border:0;"></iframe>`,
		miniApp, url.QueryEscape(p.ID), attribute.Replace(p.Title), p.miniHeight())
}

// ems is a width at the cover's type: a wide character 1, a narrow one ½.
func ems(s string) (w float64) {
	for _, r := range s {
		if r < 0x2e80 {
			w += 0.5
		} else {
			w++
		}
	}
	return w
}

func (p Packet) miniHeight() int {
	lines := 0
	for _, l := range strings.Split(p.BeforeInfo, "\n") {
		if strings.TrimSpace(l) != "" {
			lines += max(1, int(math.Ceil(ems(l)/29)))
		}
	}
	page := 490 + []int{0, 48, 72, 100}[min(lines, 3)]
	if ems(p.Title) >= 16 {
		page += 34
	}
	rows, used := 1, 0.0 // of tags, on a phone
	for _, t := range p.tags() {
		w := ems(t)*13 + 22
		switch {
		case used > 0 && used+8+w > 277:
			rows, used = rows+1, w
		case used > 0:
			used += 8 + w
		default:
			used = w
		}
	}
	page += (rows - 1) * 34
	scoped := p.Scope != nil && len(p.Scope.Levels)+len(p.Scope.Users) > 0
	claimed := 620
	switch {
	case p.Participation == "code" || p.HumanCheck:
		page, claimed = page+106, 0
	case p.Participation == "password" && scoped:
		page += 116
	case p.Participation == "password":
		page += 86
	case scoped:
		page += 58
	}
	return (max(page, claimed) + 68 + 12 + 9) / 10 * 10
}

// tags are the cover's labels.
func (p Packet) tags() (tags []string) {
	mode := p.Reward.Mode
	if mode == "" {
		mode = "fixed"
	}
	play := map[string]string{"fixed": "固定均分", "random": "拼手气", "custom": "自定义金额", "timed_draw": "限时开奖", "code": "代码判定"}[mode]
	if mode == "random" || mode == "timed_draw" {
		switch p.Reward.Algorithm {
		case "double_mean_v1":
			play += " · 微信同款"
		case "bounded_mean_v1":
			play += " · 支付宝同款"
		}
	}
	switch {
	case mode == "code":
		tags = append(tags, play)
		if p.Judge != nil && p.Judge.Network != nil {
			tags = append(tags, "联网")
		}
	case p.Participation == "password":
		tags = append(tags, "口令红包", play)
	default:
		tags = append(tags, "无需口令", play)
	}
	if p.Scope != nil {
		tags = append(tags, p.scopeTag())
	}
	if p.Funding == "balance" {
		tags = append(tags, "🐟额")
	}
	if p.Points != nil {
		tags = append(tags, "三方｜"+p.Points.Name)
	}
	if p.PageOnly && mode != "code" {
		tags = append(tags, "关闭首页领取")
	}
	if p.HumanCheck {
		tags = append(tags, "需人机验证")
	}
	return tags
}

func (p Packet) scopeTag() string {
	n := len(p.Scope.Users)
	if p.Scope.Levels == nil {
		return fmt.Sprintf("仅限指定的 %d 人", n)
	}
	levels := slices.Clone(p.Scope.Levels)
	slices.Sort(levels)
	levels = slices.Compact(levels)
	var runs [][2]int
	for _, l := range levels {
		if k := len(runs) - 1; k >= 0 && l == runs[k][1]+1 {
			runs[k][1] = l
		} else {
			runs = append(runs, [2]int{l, l})
		}
	}
	var parts []string
	for _, r := range runs {
		if r[0] == r[1] {
			parts = append(parts, fmt.Sprintf("Lv%d", r[0]))
		} else {
			parts = append(parts, fmt.Sprintf("Lv%d–%d", r[0], r[1]))
		}
	}
	text, gap := strings.Join(parts, "、"), " "
	if len(runs) == 1 && runs[0][0] != runs[0][1] && runs[0][1] == 4 {
		text, gap = fmt.Sprintf("Lv%d 及以上", runs[0][0]), ""
	}
	if n == 0 {
		return "仅限 " + text
	}
	return fmt.Sprintf("仅限 %s%s或指定的 %d 人", text, gap, n)
}
