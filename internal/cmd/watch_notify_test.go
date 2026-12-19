package cmd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zalando/go-keyring"

	"hb/internal/auth"
	"hb/internal/notify"
	"hb/internal/provider/lafish"
)

func passwordCard(n int, author string) lafish.DiscoveryCard {
	return lafish.DiscoveryCard{
		ID: fmt.Sprintf("%08d-1111-4111-8111-111111111111", n), Title: fmt.Sprintf("口令包%d", n), Status: "active", ParticipationMode: "password",
		Author:   lafish.ActivityAuthor{ID: author, Username: author},
		Quantity: lafish.PublicQuantity{Mode: "exact", Total: 3, Remaining: 3},
	}
}

// notices runs hb watch over the rounds (newest packet first in each) and
// returns what it notified of, and its output.
func notices(t *testing.T, mode string, sendErr error, rounds ...[]lafish.DiscoveryCard) ([]notify.Message, string) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	fc := &fakeWatchClient{
		viewer: lafish.Viewer{ID: "me", Username: "tester"},
		active: func(call int) (lafish.DiscoveryList, error) { return lafish.DiscoveryList{Items: rounds[call-1]}, nil },
	}
	var out bytes.Buffer
	now := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	w := newWatcher(fc, auth.Session{Token: "hbp_0123456789abcdef0123456789abcdef"}, watchOptions{Interval: 10 * time.Second, NoUpcoming: true}, &out)
	w.now = func() time.Time { return now }
	w.sleep = func(_ context.Context, d time.Duration) error {
		now = now.Add(d)
		if d >= minWatchInterval && fc.activeCalls == len(rounds) {
			return context.Canceled
		}
		return nil
	}
	var sent []notify.Message
	taken := make(chan struct{}, 16)
	w.notices = newNoticer(context.Background(), mode, outlet{desktopOutlet, func(_ context.Context, m notify.Message) error {
		sent = append(sent, m)
		taken <- struct{}{}
		return sendErr
	}})
	if err := w.run(ctx); err != nil {
		t.Fatal(err)
	}
	w.notices.close()
	if sendErr != nil && len(taken) > 0 {
		w.endNoticeRound()
		w.endNoticeRound() // said once only
	}
	return sent, out.String()
}

func TestWatchNotifiesOfWhatThePersonMustDo(t *testing.T) {
	direct := lafish.DiscoveryCard{
		ID: idDirect, Title: "直接领", Status: "active", ParticipationMode: "direct",
		Author: lafish.ActivityAuthor{ID: "u2", Username: "alice"}, Quantity: lafish.PublicQuantity{Mode: "exact", Total: 1, Remaining: 1},
	}
	level := passwordCard(9, "u2")
	level.Scope = &lafish.PublicClaimScope{Users: []lafish.ScopeUser{{Username: "someone"}}}
	rounds := [][]lafish.DiscoveryCard{
		{passwordCard(2, "u2"), passwordCard(1, "u2")},                // there at the start: one notice
		{direct, level, passwordCard(4, "me"), passwordCard(3, "u2")}, // one worth a notice
		{passwordCard(3, "u2")},                                       // seen already
		{passwordCard(8, "a"), passwordCard(7, "a"), passwordCard(6, "a"), passwordCard(5, "a"), passwordCard(10, "a")}, // five at once
	}
	sent, _ := notices(t, notifyManual, nil, rounds...)
	var titles []string
	for _, m := range sent {
		titles = append(titles, m.Title)
	}
	want := []string{"hb watch 开始了", "hb · 口令包3", "hb · 口令包10", "hb · 口令包5", "hb · 口令包6", "hb watch"}
	if strings.Join(titles, "|") != strings.Join(want, "|") {
		t.Fatalf("titles = %q, want %q", titles, want)
	}
	if !strings.Contains(sent[0].Body, "2 个") || !strings.Contains(sent[5].Body, "2 个") {
		t.Errorf("counts: %q, %q", sent[0].Body, sent[5].Body)
	}
	if m := sent[1]; !strings.Contains(m.Body, "口令") || !strings.Contains(m.Body, "@u2") || m.Link != passwordCard(3, "u2").Link() {
		t.Errorf("message = %+v", m)
	}

	sent, _ = notices(t, notifyAll, nil, nil, []lafish.DiscoveryCard{direct})
	if len(sent) != 1 || sent[0].Title != "hb · 已领取 1.00 LDC" {
		t.Errorf("all: %+v", sent)
	}
}

func TestWatchSaysOnceThatNotificationsFail(t *testing.T) {
	_, out := notices(t, notifyManual, errors.New("坏了"), nil, []lafish.DiscoveryCard{passwordCard(1, "a")}, []lafish.DiscoveryCard{passwordCard(2, "a")})
	if strings.Count(out, "系统通知 发不出去：坏了") != 1 || !strings.Contains(out, "口令包2") {
		t.Errorf("output:\n%s", out)
	}
}

func TestNoticerKeepsOutletsApart(t *testing.T) {
	var got []string
	stuck := make(chan struct{})
	n := newNoticer(context.Background(), notifyManual,
		outlet{"ntfy", func(context.Context, notify.Message) error { <-stuck; return errors.New("坏了") }},
		outlet{"bark", func(_ context.Context, m notify.Message) error {
			if got = append(got, m.Title); len(got) == 2 {
				close(stuck) // only once both came through here
			}
			return nil
		}})
	n.put(notify.Message{Title: "a"})
	n.put(notify.Message{Title: "b"})
	n.close()
	if errs := n.endRound(); len(errs) != 1 || errs[0].Error() != "ntfy 发不出去：坏了" {
		t.Errorf("errs = %v", errs)
	}
	if strings.Join(got, "") != "ab" {
		t.Errorf("got %q", got)
	}
}

func TestWatchNotifyOption(t *testing.T) {
	t.Setenv("HB_HOME", t.TempDir())
	keyring.MockInit()                               // no login left by another test
	t.Setenv(lafish.EnvOrigin, "http://127.0.0.1:1") // and never the real site
	if _, err := runCmd(t, "watch", "--notify=loud"); err == nil || !strings.Contains(err.Error(), "manual") {
		t.Errorf("a wrong --notify: %v", err)
	}
	config := func(text string) {
		if err := os.WriteFile(filepath.Join(os.Getenv("HB_HOME"), "config.toml"), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	config("[watch]\nnotify = \"loud\"\n")
	if _, err := runCmd(t, "watch"); err == nil || !strings.Contains(err.Error(), "loud") {
		t.Errorf("a wrong setting: %v", err)
	}
	// the option wins over the file: this gets as far as the missing login
	if _, err := runCmd(t, "watch", "--notify"); err == nil || !strings.Contains(err.Error(), "还没有登录") {
		t.Errorf("--notify over the file: %v", err)
	}
}
