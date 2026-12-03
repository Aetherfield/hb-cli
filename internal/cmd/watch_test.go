package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"hb/internal/auth"
	"hb/internal/httpx"
	"hb/internal/provider/lafish"
)

type fakeWatchClient struct {
	viewer   lafish.Viewer
	active   func(call int) (lafish.DiscoveryList, error)
	upcoming func(call int) (lafish.DiscoveryList, error)
	claim    func(id string, call int) (lafish.ClaimOutcome, error)

	activeCalls   int
	upcomingCalls int
	claimCalls    []string
}

func (f *fakeWatchClient) GetViewer(_ context.Context, _ auth.Session) (lafish.Viewer, error) {
	return f.viewer, nil
}

func (f *fakeWatchClient) ListSquare(_ context.Context, _ auth.Session, opts lafish.SquareOptions) (lafish.DiscoveryList, error) {
	if opts.Status == "upcoming" {
		f.upcomingCalls++
		if f.upcoming != nil {
			return f.upcoming(f.upcomingCalls)
		}
		return lafish.DiscoveryList{}, nil
	}
	f.activeCalls++
	if f.active != nil {
		return f.active(f.activeCalls)
	}
	return lafish.DiscoveryList{}, nil
}

func (f *fakeWatchClient) ClaimDirectOutcome(_ context.Context, _ auth.Session, id string) (lafish.ClaimOutcome, error) {
	f.claimCalls = append(f.claimCalls, id)
	if f.claim != nil {
		return f.claim(id, len(f.claimCalls))
	}
	return lafish.ClaimOutcome{Result: "claimed", Claim: &lafish.ClaimDetail{ID: "c-" + id, Amount: "1.00"}}, nil
}

const (
	idDirect    = "11111111-1111-4111-8111-111111111111"
	idDraw      = "22222222-2222-4222-8222-222222222222"
	idMineDone  = "33333333-3333-4333-8333-333333333333"
	idSelf      = "44444444-4444-4444-8444-444444444444"
	idHuman     = "55555555-5555-4555-8555-555555555555"
	idPass      = "66666666-6666-4666-8666-666666666666"
	idScope     = "77777777-7777-4777-8777-777777777777"
	idScheduled = "88888888-8888-4888-8888-888888888888"
)

func TestWatchAutoClaimsDirectAndAutoRegistersTimedDraw(t *testing.T) {
	lv2 := 2
	fc := &fakeWatchClient{
		viewer: lafish.Viewer{ID: "me", Username: "tester", TrustLevel: &lv2},
		active: func(int) (lafish.DiscoveryList, error) {
			return lafish.DiscoveryList{
				Total: 7,
				Items: []lafish.DiscoveryCard{
					// Newest first, so watcher processes from bottom to top:
					{
						ID: idDraw, Title: "晚间定时抽奖", Status: "active", ParticipationMode: "direct",
						Author:   lafish.ActivityAuthor{ID: "u2", Username: "alice"},
						Quantity: lafish.PublicQuantity{Mode: "exact", Total: 3, Remaining: 3},
						Reward:   &lafish.ActivityRewardSummary{Mode: "timed_draw", TotalAmount: "30.00"},
						Draw:     &lafish.DrawSummary{State: "waiting"},
					},
					{
						ID: idDirect, Title: "直接发福利\x1b[31m\n换行", Status: "active", ParticipationMode: "direct",
						Author:   lafish.ActivityAuthor{ID: "u3", Username: "bob"},
						Quantity: lafish.PublicQuantity{Mode: "exact", Total: 5, Remaining: 2},
						Reward:   &lafish.ActivityRewardSummary{Mode: "random", TotalAmount: "10.00"},
					},
					{
						ID: idHuman, Title: "验证红包", Status: "active", ParticipationMode: "direct", HumanCheck: true, HumanCheckMethod: "turnstile",
						Author:   lafish.ActivityAuthor{ID: "u3", Username: "bob"},
						Quantity: lafish.PublicQuantity{Mode: "exact", Total: 5, Remaining: 5},
					},
					{
						ID: idPass, Title: "猜口令", Status: "active", ParticipationMode: "password",
						Author:   lafish.ActivityAuthor{ID: "u3", Username: "bob"},
						Quantity: lafish.PublicQuantity{Mode: "exact", Total: 5, Remaining: 5},
					},
					{
						ID: idScope, Title: "大佬专享", Status: "active", ParticipationMode: "direct",
						Author:   lafish.ActivityAuthor{ID: "u3", Username: "bob"},
						Quantity: lafish.PublicQuantity{Mode: "exact", Total: 5, Remaining: 5},
						Scope:    &lafish.PublicClaimScope{Levels: []int{3, 4}},
					},
					{
						ID: idSelf, Title: "我自己发的", Status: "active", ParticipationMode: "direct",
						Author:   lafish.ActivityAuthor{ID: "me", Username: "tester"},
						Quantity: lafish.PublicQuantity{Mode: "exact", Total: 5, Remaining: 5},
					},
					{
						ID: idMineDone, Title: "之前领过的", Status: "active", ParticipationMode: "direct",
						Author:   lafish.ActivityAuthor{ID: "u3", Username: "bob"},
						Quantity: lafish.PublicQuantity{Mode: "exact", Total: 5, Remaining: 4},
						MyClaim:  &lafish.MyClaimRef{ID: "old"},
					},
				},
			}, nil
		},
		claim: func(id string, _ int) (lafish.ClaimOutcome, error) {
			if id == idDirect {
				return lafish.ClaimOutcome{Result: "claimed", Claim: &lafish.ClaimDetail{ID: "c1", Amount: "2.50"}}, nil
			}
			if id == idDraw {
				return lafish.ClaimOutcome{Result: "registered", Registration: &lafish.RegistrationDetail{ID: "r1", DrawAt: "2026-11-28T15:00:00Z"}}, nil
			}
			t.Fatalf("unexpected claim for %s", id)
			return lafish.ClaimOutcome{}, nil
		},
	}

	var out bytes.Buffer
	now := time.Date(2026, 11, 28, 14, 0, 0, 0, time.UTC)
	w := newWatcher(fc, auth.Session{Token: "hbp_0123456789abcdef0123456789abcdef"}, watchOptions{
		Interval: 10 * time.Second,
		Once:     true,
	}, &out)
	w.now = func() time.Time { return now }
	w.sleep = func(_ context.Context, d time.Duration) error {
		now = now.Add(d)
		return nil
	}

	if err := w.run(context.Background()); err != nil {
		t.Fatal(err)
	}

	if len(fc.claimCalls) != 2 || fc.claimCalls[0] != idDirect || fc.claimCalls[1] != idDraw {
		t.Fatalf("expected [idDirect, idDraw], got %v", fc.claimCalls)
	}
	if w.claimedCount != 1 || w.registeredCount != 1 {
		t.Fatalf("counts: claimed=%d registered=%d", w.claimedCount, w.registeredCount)
	}

	text := out.String()
	if strings.Contains(text, "\x1b[31m") {
		t.Fatalf("untrusted ANSI escape leaked into output:\n%s", text)
	}
	if strings.Contains(text, "之前领过的") {
		t.Errorf("already-claimed packet on startup should be silent:\n%s", text)
	}
	for _, want := range []string{
		"已领取 2.50 LDC",
		"直接发福利 换行",
		"已报名定时开奖",
		"晚间定时抽奖",
		"需要 Turnstile 人机验证，hb 不替你过",
		"口令红包",
		"仅限 Lv3/Lv4，跳过",
		"自己发的红包，跳过",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("output missing %q:\n%s", want, text)
		}
	}
}

func TestWatchWakesEarlyForUpcomingScheduledPacket(t *testing.T) {
	base := time.Date(2026, 11, 28, 11, 59, 55, 0, time.UTC)
	openAt := base.Add(3 * time.Second) // 3s later, earlier than 10s poll interval!
	now := base

	fc := &fakeWatchClient{
		viewer: lafish.Viewer{
			ID:       "me",
			Username: "tester",
			AttemptCooldown: &lafish.AttemptCooldown{
				ServerTime: base.UnixMilli(),
			},
		},
		upcoming: func(call int) (lafish.DiscoveryList, error) {
			if call == 1 {
				return lafish.DiscoveryList{
					Total: 1,
					Items: []lafish.DiscoveryCard{{
						ID:                idScheduled,
						Title:             "整点定时开放抽奖",
						Status:            "draft",
						ParticipationMode: "direct",
						ScheduledOpenAt:   openAt.Format(time.RFC3339),
						Author:            lafish.ActivityAuthor{ID: "u2", Username: "host"},
						Reward:            &lafish.ActivityRewardSummary{Mode: "timed_draw", TotalAmount: "88.00"},
						Draw:              &lafish.DrawSummary{State: "waiting"},
					}},
				}, nil
			}
			return lafish.DiscoveryList{}, nil
		},
		claim: func(id string, _ int) (lafish.ClaimOutcome, error) {
			if now.Before(openAt) {
				t.Errorf("fired before scheduledOpenAt: now=%s openAt=%s", now, openAt)
			}
			return lafish.ClaimOutcome{
				Result:       "registered",
				Registration: &lafish.RegistrationDetail{ID: "reg-sched", DrawAt: "2026-11-28T13:00:00Z"},
			}, nil
		},
	}

	ctx, cancel := context.WithCancel(context.Background())
	var sleeps []time.Duration
	var out bytes.Buffer
	w := newWatcher(fc, auth.Session{Token: "hbp_0123456789abcdef0123456789abcdef"}, watchOptions{
		Interval: 10 * time.Second,
	}, &out)
	w.now = func() time.Time { return now }
	w.sleep = func(_ context.Context, d time.Duration) error {
		sleeps = append(sleeps, d)
		now = now.Add(d)
		if len(sleeps) >= 2 {
			cancel()
			return context.Canceled
		}
		return nil
	}

	if err := w.run(ctx); err != nil {
		t.Fatal(err)
	}
	if len(sleeps) < 1 || sleeps[0] != 3*time.Second+scheduleFireDelay {
		t.Fatalf("expected first wakeup at 3.25s for scheduled packet, got %v", sleeps)
	}
	if len(fc.claimCalls) != 1 || fc.claimCalls[0] != idScheduled {
		t.Fatalf("claimCalls=%v", fc.claimCalls)
	}
	text := out.String()
	for _, want := range []string{"即将开放", "到点将自动报名", "已报名定时开奖", "整点定时开放抽奖"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q:\n%s", want, text)
		}
	}
}

func TestWatchRateLimitBacksOffAndRetriesAtMostOnce(t *testing.T) {
	now := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	fc := &fakeWatchClient{
		viewer: lafish.Viewer{ID: "me", Username: "tester"},
		active: func(int) (lafish.DiscoveryList, error) {
			return lafish.DiscoveryList{
				Items: []lafish.DiscoveryCard{{
					ID: idDirect, Title: "限流测试", Status: "active", ParticipationMode: "direct",
					Author:   lafish.ActivityAuthor{ID: "u2", Username: "alice"},
					Quantity: lafish.PublicQuantity{Mode: "exact", Total: 5, Remaining: 5},
				}},
			}, nil
		},
		claim: func(_ string, _ int) (lafish.ClaimOutcome, error) {
			return lafish.ClaimOutcome{}, &httpx.RateLimitedError{RetryAfter: 6 * time.Second}
		},
	}

	ctx, cancel := context.WithCancel(context.Background())
	ticks := 0
	var out bytes.Buffer
	w := newWatcher(fc, auth.Session{Token: "hbp_0123456789abcdef0123456789abcdef"}, watchOptions{
		Interval:   5 * time.Second,
		NoUpcoming: true,
	}, &out)
	w.now = func() time.Time { return now }
	w.sleep = func(_ context.Context, d time.Duration) error {
		now = now.Add(d)
		ticks++
		if ticks >= 3 {
			cancel()
			return context.Canceled
		}
		return nil
	}

	if err := w.run(ctx); err != nil {
		t.Fatal(err)
	}
	if len(fc.claimCalls) != 2 {
		t.Fatalf("expected 1 initial attempt + 1 retry max, got %d calls", len(fc.claimCalls))
	}
}

func TestWatchJSONModeAndNoClaimAndNoRegister(t *testing.T) {
	fc := &fakeWatchClient{
		viewer: lafish.Viewer{ID: "me", Username: "tester"},
		active: func(int) (lafish.DiscoveryList, error) {
			return lafish.DiscoveryList{
				Items: []lafish.DiscoveryCard{
					{
						ID: idDraw, Title: "抽奖包", Status: "active", ParticipationMode: "direct",
						Author: lafish.ActivityAuthor{ID: "u2", Username: "alice"},
						Reward: &lafish.ActivityRewardSummary{Mode: "timed_draw", TotalAmount: "20.00"},
						Draw:   &lafish.DrawSummary{State: "waiting"},
					},
					{
						ID: idDirect, Title: "直领包", Status: "active", ParticipationMode: "direct",
						Author:   lafish.ActivityAuthor{ID: "u2", Username: "alice"},
						Quantity: lafish.PublicQuantity{Mode: "exact", Total: 2, Remaining: 2},
					},
				},
			}, nil
		},
	}

	// 1) --no-register claims direct but only announces timed_draw
	var out1 bytes.Buffer
	now := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	w1 := newWatcher(fc, auth.Session{Token: "hbp_0123456789abcdef0123456789abcdef"}, watchOptions{
		Interval:   10 * time.Second,
		NoRegister: true,
		NoUpcoming: true,
		Once:       true,
		JSON:       true,
	}, &out1)
	w1.now = func() time.Time { return now }
	w1.sleep = func(_ context.Context, d time.Duration) error { now = now.Add(d); return nil }
	if err := w1.run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(fc.claimCalls) != 1 || fc.claimCalls[0] != idDirect {
		t.Fatalf("expected only direct claim, got %v", fc.claimCalls)
	}
	var events []string
	for _, line := range strings.Split(strings.TrimSpace(out1.String()), "\n") {
		var ev map[string]any
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			t.Fatalf("invalid JSON line %q: %v", line, err)
		}
		events = append(events, ev["event"].(string))
	}
	if strings.Join(events, ",") != "started,claimed,available,stopped" {
		t.Fatalf("events=%v", events)
	}

	// 2) --no-claim never calls ClaimDirectOutcome
	fc.claimCalls = nil
	var out2 bytes.Buffer
	w2 := newWatcher(fc, auth.Session{}, watchOptions{
		Interval:   10 * time.Second,
		NoClaim:    true,
		NoUpcoming: true,
		Once:       true,
	}, &out2)
	w2.now = func() time.Time { return now }
	if err := w2.run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(fc.claimCalls) != 0 {
		t.Fatalf("expected 0 claims in --no-claim mode, got %v", fc.claimCalls)
	}
}

func TestWatchRejectsTooShortIntervalAndCookieAutoClaim(t *testing.T) {
	root := NewRoot()
	root.SetOut(&bytes.Buffer{})
	root.SetErr(&bytes.Buffer{})
	root.SetArgs([]string{"watch", "--interval", "1s"})
	err := root.Execute()
	if err == nil || !strings.Contains(err.Error(), "不能小于 4s") {
		t.Fatalf("expected min interval error, got %v", err)
	}
}

func TestWatchHandlesFuzzyQuantityPackets(t *testing.T) {
	fc := &fakeWatchClient{
		viewer: lafish.Viewer{ID: "me", Username: "tester"},
		active: func(int) (lafish.DiscoveryList, error) {
			return lafish.DiscoveryList{
				Items: []lafish.DiscoveryCard{
					// Fuzzy timed_draw: registeredCount and participantLimit are nil, count omitted
					{
						ID: idDraw, Title: "模糊人数抽奖", Status: "active", ParticipationMode: "direct",
						Author:   lafish.ActivityAuthor{ID: "u2", Username: "alice"},
						Quantity: lafish.PublicQuantity{Mode: "fuzzy", Level: "plenty"},
						Reward:   &lafish.ActivityRewardSummary{Mode: "timed_draw", TotalAmount: "50.00"},
						Draw:     &lafish.DrawSummary{State: "waiting"},
					},
					// Fuzzy fixed: totalAmount and count omitted, only unitAmount is present
					{
						ID: idDirect, Title: "模糊均分包", Status: "active", ParticipationMode: "direct",
						Author:   lafish.ActivityAuthor{ID: "u2", Username: "alice"},
						Quantity: lafish.PublicQuantity{Mode: "fuzzy", Level: "low"},
						Reward:   &lafish.ActivityRewardSummary{Mode: "fixed", UnitAmount: "1.00"},
					},
					// Empty fuzzy packet on startup: ignored silently
					{
						ID: idMineDone, Title: "抢空的模糊包", Status: "active", ParticipationMode: "direct",
						Author:   lafish.ActivityAuthor{ID: "u2", Username: "alice"},
						Quantity: lafish.PublicQuantity{Mode: "fuzzy", Level: "empty"},
						Reward:   &lafish.ActivityRewardSummary{Mode: "fixed", UnitAmount: "1.00"},
					},
				},
			}, nil
		},
		claim: func(id string, _ int) (lafish.ClaimOutcome, error) {
			if id == idDirect {
				return lafish.ClaimOutcome{Result: "claimed", Claim: &lafish.ClaimDetail{ID: "c1", Amount: "1.00"}}, nil
			}
			return lafish.ClaimOutcome{Result: "registered", Registration: &lafish.RegistrationDetail{ID: "r1", DrawAt: "2026-12-03T12:00:00Z"}}, nil
		},
	}

	var out bytes.Buffer
	now := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	w := newWatcher(fc, auth.Session{Token: "hbp_0123456789abcdef0123456789abcdef"}, watchOptions{
		Interval:   10 * time.Second,
		NoUpcoming: true,
		Once:       true,
	}, &out)
	w.now = func() time.Time { return now }
	w.sleep = func(_ context.Context, d time.Duration) error { now = now.Add(d); return nil }

	if err := w.run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(fc.claimCalls) != 2 || fc.claimCalls[0] != idDirect || fc.claimCalls[1] != idDraw {
		t.Fatalf("expected both fuzzy packets claimed/registered, got %v", fc.claimCalls)
	}
	if strings.Contains(out.String(), "抢空的模糊包") {
		t.Errorf("empty fuzzy packet should be skipped:\n%s", out.String())
	}
	if !strings.Contains(out.String(), "余量充足") {
		t.Errorf("expected fuzzy level text in summary:\n%s", out.String())
	}
}

func TestWatchWaitsOnFundsPausedAndClaimsWhenResumed(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	fc := &fakeWatchClient{
		viewer: lafish.Viewer{ID: "me", Username: "tester"},
		active: func(call int) (lafish.DiscoveryList, error) {
			switch call {
			case 1:
				// Poll 1: packet is paused waiting on sender's merchant LDC balance.
				return lafish.DiscoveryList{
					Items: []lafish.DiscoveryCard{{
						ID: idDirect, Title: "等补款的红包", Status: "active", ParticipationMode: "direct",
						Author:      lafish.ActivityAuthor{ID: "u2", Username: "alice"},
						Quantity:    lafish.PublicQuantity{Mode: "fuzzy", Level: "plenty"},
						Reward:      &lafish.ActivityRewardSummary{Mode: "fixed", UnitAmount: "2.00"},
						FundsPaused: &lafish.FundsPaused{StopAt: "2026-12-06T10:00:00Z"},
					}},
				}, nil
			default:
				// Poll 2: sender topped up, fundsPaused cleared -> should claim now.
				cancel()
				return lafish.DiscoveryList{
					Items: []lafish.DiscoveryCard{{
						ID: idDirect, Title: "等补款的红包", Status: "active", ParticipationMode: "direct",
						Author:   lafish.ActivityAuthor{ID: "u2", Username: "alice"},
						Quantity: lafish.PublicQuantity{Mode: "fuzzy", Level: "plenty"},
						Reward:   &lafish.ActivityRewardSummary{Mode: "fixed", UnitAmount: "2.00"},
					}},
				}, nil
			}
		},
		claim: func(string, int) (lafish.ClaimOutcome, error) {
			return lafish.ClaimOutcome{Result: "claimed", Claim: &lafish.ClaimDetail{ID: "c1", Amount: "2.00"}}, nil
		},
	}

	var out bytes.Buffer
	now := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	w := newWatcher(fc, auth.Session{Token: "hbp_0123456789abcdef0123456789abcdef"}, watchOptions{
		Interval:   10 * time.Second,
		NoUpcoming: true,
	}, &out)
	w.now = func() time.Time { return now }
	w.sleep = func(ctx context.Context, d time.Duration) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		now = now.Add(d)
		return nil
	}

	if err := w.run(ctx); err != nil {
		t.Fatal(err)
	}
	if len(fc.claimCalls) != 1 || fc.claimCalls[0] != idDirect {
		t.Fatalf("expected 0 claims while paused and 1 claim after resume, got %v", fc.claimCalls)
	}
	if !strings.Contains(out.String(), "商户余额不足") || !strings.Contains(out.String(), "已领取 2.00 LDC") {
		t.Errorf("unexpected output:\n%s", out.String())
	}
}
