package kddb

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

type reported struct {
	mu    sync.Mutex
	runs  map[string]bool
	moves []int
	err   error
}

func (r *reported) report(_ context.Context, _ int64, _, run string, moves int) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.runs == nil {
		r.runs = map[string]bool{}
	}
	r.runs[run] = true
	r.moves = append(r.moves, moves)
	return r.err
}

func (r *reported) said() []int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]int(nil), r.moves...)
}

func dig(t *testing.T, c *Client, times int) {
	t.Helper()
	for range times {
		ctx, cancel := context.WithCancel(context.Background())
		if a, err := c.Dig(ctx, 1, 4); err != nil || !a.OK {
			t.Fatalf("%+v %v", a, err)
		}
		cancel()
	}
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); !ok(); time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("never: " + what)
		}
	}
}

func TestLookingIsNotReported(t *testing.T) {
	f := newFake(t)
	c := New(f.srv.URL, "hb1", identity)
	var r reported
	c.Report = r.report
	if _, err := c.State(context.Background()); err != nil {
		t.Fatal(err)
	}
	c.Close()
	if len(r.said()) != 0 {
		t.Fatal("looking is not playing")
	}
}

func TestTheFirstMoveIsReportedAtOnceAndTheRestOnClose(t *testing.T) {
	f := newFake(t)
	c := New(f.srv.URL, "hb1", identity)
	var r reported
	c.Report = func(ctx context.Context, uid int64, token, run string, moves int) error {
		if uid != 7 || token != "idtoken-for-N0NCE" || len(run) != 32 {
			t.Errorf("uid=%d token=%q run=%q", uid, token, run)
		}
		return r.report(ctx, uid, token, run, moves)
	}
	dig(t, c, 1)
	eventually(t, "the first move", func() bool { return len(r.said()) == 1 })
	dig(t, c, 4)
	c.Close()
	if s := r.said(); len(s) != 2 || s[0] != 1 || s[1] != 5 || len(r.runs) != 1 {
		t.Fatalf("said=%v runs=%v, want 1 then 5 in one run", s, r.runs)
	}
}

func TestLaterMovesAreReportedWithoutClose(t *testing.T) {
	f := newFake(t)
	c := New(f.srv.URL, "hb1", identity)
	c.rep.every = 20 * time.Millisecond
	var r reported
	c.Report = r.report
	dig(t, c, 6)
	eventually(t, "all six", func() bool { s := r.said(); return len(s) > 0 && s[len(s)-1] == 6 })
}

func TestAFailedReportDoesNotTouchTheGameAndIsTriedAFewTimes(t *testing.T) {
	f := newFake(t)
	c := New(f.srv.URL, "hb1", identity)
	c.rep.every = time.Millisecond
	r := reported{err: errors.New("down")}
	c.Report = r.report
	dig(t, c, 1)
	eventually(t, "every try", func() bool { return len(r.said()) == reportTries })
	dig(t, c, 5)
	time.Sleep(20 * time.Millisecond)
	if n := len(r.said()); n != reportTries {
		t.Fatalf("reports=%d, want %d", n, reportTries)
	}
	c.Close()
	if s := r.said(); len(s) != reportTries+1 || s[reportTries] != 6 {
		t.Fatalf("said=%v, want one last try with all six", s)
	}
}
