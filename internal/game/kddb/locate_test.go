package kddb

import (
	"context"
	"reflect"
	"testing"
)

func spotsState() State {
	a := card(1, 0, 0, 5)
	a.Torches = []Torch{{At: 12, Level: 0, V: 2}, {At: 0, Level: 2, V: 2}}
	done := card(4, 2, 0, 5) // every cell dug: its torch is of no use
	for i := range done.Cells {
		done.Cells[i] = &OpenCell{Kind: "coal"}
	}
	done.Torches = []Torch{{At: 6, Level: 0, V: 2}}
	v := card(3, 1, 1, 5)
	v.Fixed = map[string]string{"7": "vault", "9": "vault", "11": "vault"}
	v.Vaults = map[string]int{"7": 2, "9": 0, "11": 1}
	closed := card(5, 3, 0, 5)
	closed.Closed, closed.Torches = true, []Torch{{At: 6, Level: 0, V: 2}}
	return State{Game: PublicGame{Cards: []PublicCard{v, done, a, stall("sell"), closed}},
		Me: Me{VaultsOpened: []string{"3:11"}}}
}

func TestSpotsAreWhatCanStillBeUsed(t *testing.T) {
	want := []spot{{"orange", 1, 0}, {"green", 1, 12}, {"shop", 2, 0}, {"vault", 3, 7}}
	if got := spots(spotsState(), ""); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v", got)
	}
	if got := spots(spotsState(), "green"); !reflect.DeepEqual(got, want[1:2]) {
		t.Fatalf("got %+v", got)
	}
}

func TestJumpGoesRoundAndNeverActs(t *testing.T) {
	g := &fakeGame{}
	m := NewModel(context.Background(), g, nil, Options{})
	m.loaded, m.st = true, spotsState()
	m.selectCard(1)
	at := func() [2]int { return [2]int{m.current().ID, m.cur} }
	order := [][2]int{{1, 12}, {2, 0}, {3, 7}, {1, 0}}
	for i, want := range order { // from card 1, cell 0
		run(t, m, key(m, "n"))
		if at() != want {
			t.Fatalf("n %d: at %v, want %v", i, at(), want)
		}
	}
	for i, want := range [][2]int{{3, 7}, {2, 0}, {1, 12}, {1, 0}} {
		run(t, m, key(m, "N"))
		if at() != want {
			t.Fatalf("N %d: at %v, want %v", i, at(), want)
		}
	}
	run(t, m, key(m, "f")) // green torches only
	run(t, m, key(m, "n"))
	if at() != [2]int{1, 12} {
		t.Fatalf("at %v", at())
	}
	run(t, m, key(m, "n")) // the only one: stays
	if at() != [2]int{1, 12} {
		t.Fatalf("at %v", at())
	}
	if g.digs != 0 || len(g.uses) != 0 {
		t.Fatal("finding something must not act")
	}
}
