package kddb

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func stall(typ string) PublicCard {
	c := card(2, 1, 0, 5)
	c.Kind, c.Finished, c.Fixed = "shop", true, map[string]string{}
	for i := 0; i < 25; i++ {
		c.Fixed[string(rune('0'+i/10))+string(rune('0'+i%10))] = "deco"
	}
	c.Shop = &Shop{Type: typ}
	if typ == "scratch" {
		c.Shop.Price, c.Shop.Sold = 12, []int{1, 0}
	} else {
		_ = json.Unmarshal([]byte(`[{"give":["money",10],"get":["dig",1],"left":2},{"give":["money",999],"get":["flint",1],"left":1}]`), &c.Shop.Rows)
	}
	return c
}

func TestTradeAsksFirstAndSendsTheRow(t *testing.T) {
	g := &fakeGame{useAnswer: UseAnswer{OK: true, Text: "买到镐子 1 次", Me: Me{Points: 40}}}
	m := NewModel(context.Background(), g, nil, Options{})
	m.loaded = true
	m.st = State{Game: PublicGame{Cards: []PublicCard{stall("sell")}}, Me: Me{Points: 50}}
	if v := m.View(); !strings.Contains(v, "杂货商") || !strings.Contains(v, "镐子 1 次") || !strings.Contains(v, "差 9.49") {
		t.Fatalf("view:\n%s", v)
	}
	run(t, m, key(m, "enter"))
	if len(g.uses) != 0 || m.mode != modeConfirm {
		t.Fatalf("a trade must be asked about first: %+v", g.uses)
	}
	run(t, m, key(m, "y"))
	if len(g.uses) != 1 || g.uses[0] != (useCall{"trade", 2, 0, ""}) {
		t.Fatalf("uses=%+v", g.uses)
	}
	run(t, m, key(m, "down"))
	run(t, m, key(m, "enter")) // the second row costs more than you have
	if len(g.uses) != 1 || m.mode == modeConfirm || g.digs != 0 {
		t.Fatalf("uses=%+v mode=%v digs=%d notice=%s", g.uses, m.mode, g.digs, m.notice)
	}
}

func TestStallStockOnlyGoesDown(t *testing.T) {
	g := PublicGame{Cards: []PublicCard{stall("sell"), stall("scratch")}}
	g.Cards[1].ID = 3
	g.Cards[0].Shop.Rows[0].Left = 1
	g.put(stall("sell"))
	late := stall("scratch")
	late.ID, late.Shop.Sold = 3, []int{0, 1}
	g.put(late)
	if g.Card(2).Shop.Rows[0].Left != 1 || g.Card(3).Shop.Sold[0] != 1 || g.Card(3).Shop.Sold[1] != 1 {
		t.Fatalf("%+v %+v", g.Card(2).Shop, g.Card(3).Shop)
	}
}

func TestFlintNeedsAnUndugCell(t *testing.T) {
	var flint itemDef
	for _, d := range itemDefs {
		if d.ID == "flint" {
			flint = d
		}
	}
	c := card(1, 0, 0, 5)
	if why := aimProblem(flint, &c, 3, Rules{}); why != "" {
		t.Fatal(why)
	}
	c.Cells[3] = &OpenCell{Kind: "coal"}
	if aimProblem(flint, &c, 3, Rules{}) == "" {
		t.Fatal("a dug cell cannot be lit")
	}
}

func TestLineModeTradesOnlyWithY(t *testing.T) {
	g := &stallGame{}
	g.useAnswer = UseAnswer{OK: true, Text: "买到镐子 1 次", Me: Me{Points: 40}}
	var out strings.Builder
	s := NewShell(context.Background(), g, nil, strings.NewReader(""), &out)
	for _, line := range []string{"trade 1", "trade 2 y", "trade 9 y", "d 1 1"} {
		if _, err := s.Exec(line); err == nil {
			t.Errorf("%q should not go through", line)
		}
	}
	if len(g.uses) != 0 || g.digs != 0 {
		t.Fatalf("uses=%+v digs=%d", g.uses, g.digs)
	}
	if _, err := s.Exec("trade 1 y"); err != nil {
		t.Fatal(err)
	}
	if len(g.uses) != 1 || g.uses[0] != (useCall{"trade", 2, 0, ""}) {
		t.Fatalf("uses=%+v", g.uses)
	}
}

// stallGame is a game whose only card is a stall.
type stallGame struct{ fakeGame }

func (g *stallGame) State(context.Context) (State, error) {
	return State{Game: PublicGame{Cards: []PublicCard{stall("sell")}}, Me: Me{Points: 50}}, nil
}
