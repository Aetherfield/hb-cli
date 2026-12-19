package kddb

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// The wandering trader's stall (docs/V3_ITEMS.md §28 in kddb, games opened
// since 2026-12-19). Its card has no cells to dig: it is a few rows, each
// "give this, get that", or a row of scratch tickets. Names and the reasons a
// row cannot be traded follow page/frontend/v3/src/shop.ts; the server decides.

// Amount is one side of a trade, sent as ["torch", 2]. "money" counts the
// packet's smallest units, "dig" pickaxe chances.
type Amount struct {
	Good  string
	Count int
}

func (a *Amount) UnmarshalJSON(b []byte) error {
	return json.Unmarshal(b, &[]any{&a.Good, &a.Count})
}

func (a Amount) MarshalJSON() ([]byte, error) { return json.Marshal([]any{a.Good, a.Count}) }

type TradeRow struct {
	Give Amount `json:"give"`
	Get  Amount `json:"get"`
	Left int    `json:"left"`
}

// Shop is a stall: sell, buy and swap have Rows; scratch has a Price and which
// tickets are Sold (what is on a ticket is not sent).
type Shop struct {
	Type  string     `json:"type"`
	Rows  []TradeRow `json:"rows,omitempty"`
	Price int        `json:"price,omitempty"`
	Sold  []int      `json:"sold,omitempty"`
}

var shopNames = map[string]struct{ name, who, out string }{
	"sell":    {"杂货商", "用待领取的买", "卖完了"},
	"buy":     {"回收商", "把用不上的卖给他", "收够了"},
	"swap":    {"换货商", "拿东西换东西", "换完了"},
	"scratch": {"刮刮乐", "挑一张买下", "卖出了"},
}

var goodNames = map[string]struct{ name, unit string }{
	"dig": {"镐子", "次"}, "torch": {"火把", "个"}, "coal": {"煤炭", "块"}, "stick": {"木棍", "根"},
	"spyglass": {"望远镜", "个"}, "map": {"藏宝图", "张"}, "shield": {"盾牌", "面"}, "key": {"试炼钥匙", "把"},
	"table": {"附魔台", "个"}, "flint": {"打火石", "个"}, "ender": {"末影箱", "个"}, "potion": {"急迫药水", "瓶"},
}

func amountWords(a Amount, step string) string {
	if a.Good == "money" {
		return FormatUnits(a.Count, step)
	}
	n, ok := goodNames[a.Good]
	if !ok {
		return fmt.Sprintf("%s %d", a.Good, a.Count)
	}
	return fmt.Sprintf("%s %d %s", n.name, a.Count, n.unit)
}

// have is how many of a good you hold (money: what you have not claimed yet).
func have(me Me, good string) int {
	switch good {
	case "money":
		return me.Points
	case "dig":
		return me.Chances
	case "coal":
		return me.Coal
	case "stick":
		return me.Stick
	case "spyglass":
		return me.Spyglasses
	case "shield":
		return me.Shields
	}
	return inv(me, func(i *Items) int {
		return map[string]int{"torch": i.Torch, "map": i.Map, "potion": i.Potion, "ender": i.Ender,
			"table": i.Table, "key": i.Key, "flint": i.Flint}[good]
	})
}

const shieldCap = 3

// size is how many lines of the stall can be chosen.
func (s *Shop) size() int {
	if s.Type == "scratch" {
		return len(s.Sold)
	}
	return len(s.Rows)
}

func (s *Shop) title() string {
	if n, ok := shopNames[s.Type]; ok {
		return "流浪商人·" + n.name
	}
	return "流浪商人"
}

// line is one row in words, and why it cannot be traded now ("" if it can).
func (s *Shop) line(i int, me Me, step string) (text, blocked string) {
	if i < 0 || i >= s.size() {
		return "", "摊子上没有这一行"
	}
	out := shopNames[s.Type].out
	if s.Type == "scratch" {
		text = fmt.Sprintf("刮刮卡 %d  %s", i+1, FormatUnits(s.Price, step))
		switch {
		case s.Sold[i] != 0:
			return text, out
		case me.Points < s.Price:
			return text, "差 " + FormatUnits(s.Price-me.Points, step)
		}
		return text, ""
	}
	r := s.Rows[i]
	text = fmt.Sprintf("%s → %s  剩 %d", amountWords(r.Give, step), amountWords(r.Get, step), r.Left)
	short := r.Give.Count - have(me, r.Give.Good)
	switch {
	case r.Left <= 0:
		return text, firstNonEmpty(out, "没有了")
	case r.Get.Good == "shield" && me.Shields+r.Get.Count > shieldCap:
		return text, "盾牌带满了"
	case short > 0 && r.Give.Good == "money":
		return text, "差 " + FormatUnits(short, step)
	case short > 0:
		return text, "你的不够"
	}
	return text, ""
}

// ask is the question before a trade.
func (s *Shop) ask(i int, step string) string {
	if s.Type == "scratch" {
		return fmt.Sprintf("花 %s 买第 %d 张刮刮卡？", FormatUnits(s.Price, step), i+1)
	}
	return fmt.Sprintf("用 %s 换 %s？", amountWords(s.Rows[i].Give, step), amountWords(s.Rows[i].Get, step))
}

// item is the API's name for trading here.
func (s *Shop) item() string {
	if s.Type == "scratch" {
		return "scratch"
	}
	return "trade"
}

// later merges an older copy of the same stall: stock only goes down, and a
// card push has no sequence number, so an older one may arrive last.
func (s *Shop) later(old *Shop) {
	if s == nil || old == nil || s.Type != old.Type {
		return
	}
	for i := range s.Rows {
		if i < len(old.Rows) {
			s.Rows[i].Left = min(s.Rows[i].Left, old.Rows[i].Left)
		}
	}
	for i := range s.Sold {
		if i < len(old.Sold) {
			s.Sold[i] = max(s.Sold[i], old.Sold[i])
		}
	}
}

// tradeStopped is why nobody can trade now, or "". Running out of pickaxes does
// not stop trading; claiming does.
func tradeStopped(st State, wrapUp bool) string {
	switch {
	case st.Me.Status == "claimed":
		return "你已经领取了，不能再交易"
	case st.Game.Over:
		return "奖池已经分完，游戏结束了"
	case wrapUp:
		return "已进入收尾，停止交易了"
	}
	return ""
}

var tradeDef = itemDef{ID: "trade", Name: "流浪商人"}

func stallHead(c PublicCard) string {
	return lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(biomeColor["shop"])).
		Render(fmt.Sprintf("#%d · %s", c.ID, c.Shop.title())) + "  " + dim.Render(shopNames[c.Shop.Type].who)
}

// stallRow is the chosen row: the cursor, kept on the stall.
func (m *Model) stallRow(c *PublicCard) int {
	return max(0, min(m.cur, c.Shop.size()-1))
}

func (m *Model) stallView(c PublicCard) string {
	var b strings.Builder
	b.WriteString(stallHead(c) + "\n")
	m.hit.size, m.hit.cardID = 0, c.ID // no cells to click
	for i := 0; i < c.Shop.size(); i++ {
		text, blocked := c.Shop.line(i, m.st.Me, m.step)
		mark := "  "
		if i == m.stallRow(&c) {
			mark = "▸ "
			text = bold.Render(text)
		} else if blocked != "" {
			text = dim.Render(text)
		}
		if blocked != "" {
			text += "  " + warn.Render(blocked)
		}
		b.WriteString("\n" + mark + text)
	}
	b.WriteString("\n\n" + dim.Render("↑↓ 选一行  回车 交易（会再问）  ←→ 换卡") + "\n")
	return b.String()
}

// askTrade asks before trading the chosen row.
func (m *Model) askTrade(c *PublicCard) {
	if m.mode == modeAim {
		m.notice = "这是流浪商人的摊子，用不了道具；按 Esc 放下道具再交易。"
		return
	}
	if why := tradeStopped(m.st, m.wrapUpStarted()); why != "" {
		m.notice = why
		return
	}
	i, id, item := m.stallRow(c), c.ID, c.Shop.item()
	if _, blocked := c.Shop.line(i, m.st.Me, m.step); blocked != "" {
		m.notice = "这一行换不了：" + blocked
		return
	}
	m.mode = modeConfirm
	m.notice = c.Shop.ask(i, m.step) + "  y 确认 / 其他键取消"
	m.confirm = &confirmAction{label: item, run: func() tea.Msg {
		a, err := m.game.Use(m.ctx, item, id, i, "")
		return useMsg{a, err, tradeDef}
	}}
}

// sayStall prints a stall in line mode.
func (s *Shell) sayStall(c PublicCard) {
	s.say("%s", stallHead(c))
	for i := 0; i < c.Shop.size(); i++ {
		text, blocked := c.Shop.line(i, s.st.Me, s.step)
		if blocked != "" {
			text = dim.Render(text) + "  " + warn.Render(blocked)
		}
		s.say("%d  %s", i+1, text)
	}
	s.say("%s", dim.Render("trade <第几行> y  交易一次"))
}

// cmdTrade trades one row of the stall you are at, once.
func (s *Shell) cmdTrade(args []string) error {
	if err := s.load(true); err != nil {
		return err
	}
	c := s.currentCard()
	if c == nil || c.Shop == nil {
		return errors.New("当前的卡不是流浪商人的摊子（ls 看列表，c <卡号> 换过去）")
	}
	if len(args) == 0 {
		s.sayStall(*c)
		return nil
	}
	n, err := strconv.Atoi(args[0])
	if err != nil || n < 1 || n > c.Shop.size() {
		return fmt.Errorf("第几行要在 1..%d", c.Shop.size())
	}
	if why := tradeStopped(s.st, s.wrapUp()); why != "" {
		return errors.New(why)
	}
	if _, blocked := c.Shop.line(n-1, s.st.Me, s.step); blocked != "" {
		return fmt.Errorf("这一行换不了：%s", blocked)
	}
	if len(args) != 2 || !strings.EqualFold(args[1], "y") {
		return fmt.Errorf("%s确定就写 trade %d y", c.Shop.ask(n-1, s.step), n)
	}
	ans, err := s.game.Use(s.ctx, c.Shop.item(), c.ID, n-1, "")
	if err != nil {
		return err
	}
	return s.used(tradeDef, ans)
}
