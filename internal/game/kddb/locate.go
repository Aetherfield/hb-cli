package kddb

import (
	"fmt"
	"sort"
	"strings"
)

// Finding things on a big map: lit torches, traders' stalls and vaults. Only
// what the game already shows everyone is listed, at the place where it is.
// Nothing is worked out about the cells around it, and nothing is dug.

// spot is one thing that can be found.
type spot struct {
	what  string // an id from spotKinds
	card  int
	index int
}

// spotKinds are the things, in the order the filter goes through them.
var spotKinds = []struct{ id, name string }{
	{"green", "绿火把"}, {"yellow", "黄火把"}, {"orange", "橙火把"}, {"red", "红火把"}, {"shop", "流浪商人"}, {"vault", "宝库"},
}

func spotName(id string) string {
	for _, k := range spotKinds {
		if k.id == id {
			return k.name
		}
	}
	return "全部"
}

var torchIDs = [...]string{"green", "yellow", "orange", "red"}

// canDig says whether a cell of the card is still there to dig.
func (c PublicCard) canDig(idx int) bool {
	return !c.Closed && idx < len(c.Cells) && c.Cells[idx] == nil && c.Fixed[fmt.Sprint(idx)] == ""
}

// torchInUse says whether a cell the torch lights is still to dig. The first
// item rules light the four cells around a corner, the second the 3x3 around it.
func (c PublicCard) torchInUse(t Torch) bool {
	row, col, last := t.At/c.Size, t.At%c.Size, 1
	if t.V != 2 {
		last = 0
	}
	for y := row - 1; y <= row+last; y++ {
		for x := col - 1; x <= col+last; x++ {
			if y >= 0 && x >= 0 && y < c.Size && x < c.Size && c.canDig(y*c.Size+x) {
				return true
			}
		}
	}
	return false
}

// spots lists what can still be used: torches with a cell left to dig, stalls
// with something left, vaults you can still open. want "" is every kind.
func spots(st State, want string) []spot {
	opened := map[string]bool{}
	for _, v := range st.Me.VaultsOpened {
		opened[v] = true
	}
	var out []spot
	add := func(what string, card, idx int) {
		if want == "" || want == what {
			out = append(out, spot{what, card, idx})
		}
	}
	for _, c := range st.Game.Cards {
		if c.Closed || c.Size == 0 {
			continue
		}
		if c.Shop != nil {
			if c.Shop.stocked() {
				add("shop", c.ID, 0)
			}
			continue
		}
		for _, t := range c.Torches {
			if c.torchInUse(t) {
				add(torchIDs[max(0, min(t.Level, 3))], c.ID, t.At)
			}
		}
		for at, left := range c.Vaults {
			var idx int
			if _, err := fmt.Sscan(at, &idx); err == nil && left > 0 && !opened[fmt.Sprintf("%d:%d", c.ID, idx)] {
				add("vault", c.ID, idx)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].card != out[j].card {
			return out[i].card < out[j].card
		}
		return out[i].index < out[j].index
	})
	return out
}

func (s *Shop) stocked() bool {
	for _, r := range s.Rows {
		if r.Left > 0 {
			return true
		}
	}
	for _, sold := range s.Sold {
		if sold == 0 {
			return true
		}
	}
	return false
}

// jump moves the cursor to the next (dir 1) or previous (dir -1) thing, round
// the whole map. It only moves the cursor.
func (m *Model) jump(dir int) {
	c := m.current()
	if c == nil {
		return
	}
	list := spots(m.st, m.find)
	if len(list) == 0 {
		m.notice = "地图上现在没有：" + spotName(m.find)
		return
	}
	cur := m.cur
	if c.Shop != nil {
		cur = 0 // the cursor is a row there
	}
	// the first thing past the cursor; going back, the last one before it
	n := sort.Search(len(list), func(i int) bool {
		s := list[i]
		return s.card > c.ID || s.card == c.ID && (s.index > cur || dir < 0 && s.index == cur)
	})
	if dir < 0 {
		n--
	}
	n = (n + len(list)) % len(list)
	s := list[n]
	m.selectCard(s.card)
	m.cur = s.index
	m.notice = fmt.Sprintf("%s：卡 #%d（%d/%d）", spotName(s.what), s.card, n+1, len(list))
}

// nextFind changes which kind n and N go to.
func (m *Model) nextFind() {
	next := spotKinds[0].id
	for i, k := range spotKinds {
		if k.id == m.find {
			next = ""
			if i+1 < len(spotKinds) {
				next = spotKinds[i+1].id
			}
		}
	}
	m.find = next
	m.notice = fmt.Sprintf("定位：%s（%d 个），n / N 跳过去", spotName(next), len(spots(m.st, next)))
}

// cmdFind lists the things in line mode.
func (s *Shell) cmdFind(args []string) error {
	want := ""
	if len(args) > 0 {
		for _, k := range spotKinds {
			if strings.EqualFold(args[0], k.id) || args[0] == k.name {
				want = k.id
			}
		}
		if want == "" {
			return fmt.Errorf("不认识 %q，可选 green yellow orange red shop vault", args[0])
		}
	}
	if err := s.load(true); err != nil {
		return err
	}
	list := spots(s.st, want)
	if len(list) == 0 {
		s.say("地图上现在没有：%s", spotName(want))
	}
	for _, p := range list {
		if p.what == "shop" {
			s.say("#%d  %s", p.card, s.st.Game.Card(p.card).Shop.title())
			continue
		}
		size := s.sizeOf(p.card)
		s.say("#%d  %s  第 %d 行 %d 列", p.card, spotName(p.what), p.index/size+1, p.index%size+1)
	}
	return nil
}
