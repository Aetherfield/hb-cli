package kddb

import (
	"strings"
	"testing"
)

const raiseFrame = `[{"type":"raise","seq":1,"name":"bob","amount":5000,"at":1,"pool":7000,"left":5000,"over":false,"resumed":true}]`

func ranOut() State {
	st := baseState()
	st.Game.Left, st.Game.Over = 0, true
	return st
}

func TestRaiseGrowsThePoolAndTheGameGoesOn(t *testing.T) {
	st := ranOut()
	l := ParseLive([]byte(raiseFrame))[0]
	for range 2 { // the same one twice counts once
		if !st.Apply(l) {
			t.Fatal("in sync")
		}
		if g := st.Game; g.Pool != 7000 || g.Raised != 5000 || g.Left != 5000 || g.Over {
			t.Fatalf("%+v", g)
		}
	}
}

func TestRaiseOutOfOrder(t *testing.T) {
	st := baseState()
	st.Game.Seq = 4
	if !st.Apply(ParseLive([]byte(raiseFrame))[0]) || st.Game.Pool != 7000 || st.Game.Left != 1000 {
		t.Fatalf("an older raise grows the pool and leaves what is left alone: %+v", st.Game)
	}
	if st.Apply(ParseLive([]byte(`{"type":"pool","seq":9,"pool":8000,"left":900,"over":false}`))[0]) {
		t.Fatal("digs were missed: the caller must reload")
	}
	if g := st.Game; g.Seq != 4 || g.Pool != 8000 || g.Left != 900 {
		t.Fatalf("%+v", g)
	}
}

func TestRaiseInTheFullScreenGame(t *testing.T) {
	m := newModel(t, &fakeGame{}, nil, Options{AutoClaim: true}, ranOut())
	m.claimNow = true
	m.Update(liveMsg(ParseLive([]byte(raiseFrame))[0]))
	if m.claimNow || m.maybeAutoClaim() != nil {
		t.Fatal("the game goes on and picks are left: nothing to claim yet")
	}
	if !strings.Contains(m.notice, "bob 加注了 50") || !strings.Contains(m.notice, "接着挖") {
		t.Fatal(m.notice)
	}
	if strings.Contains(m.View(), "已结束") {
		t.Fatal("still shown as over")
	}
}

func TestRaiseFoundByReloading(t *testing.T) {
	m := newModel(t, &fakeGame{}, nil, Options{}, ranOut())
	m.claimNow = true
	m.Update(stateMsg{st: baseState()})
	if m.claimNow {
		t.Fatal("the game goes on and picks are left")
	}
}

func TestRaiseWithNoPicksLeftStillAsksToClaim(t *testing.T) {
	st := ranOut()
	st.Me.Chances = 0
	m := newModel(t, &fakeGame{}, nil, Options{}, st)
	m.claimNow = true
	m.Update(liveMsg(ParseLive([]byte(raiseFrame))[0]))
	if !m.claimNow || strings.Contains(m.notice, "接着挖") {
		t.Fatalf("claimNow=%v notice=%q", m.claimNow, m.notice)
	}
}

func TestRaiseKeepsTheVoucherOnScreen(t *testing.T) {
	st := ranOut()
	st.Me.Status = "claimed"
	m := newModel(t, &fakeGame{}, nil, Options{}, st)
	m.notice = "凭证：kd3"
	m.Update(liveMsg(ParseLive([]byte(raiseFrame))[0]))
	if m.notice != "凭证：kd3" {
		t.Fatal(m.notice)
	}
}
