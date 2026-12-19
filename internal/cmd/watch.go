package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"hb/internal/auth"
	"hb/internal/httpx"
	"hb/internal/notify"
	"hb/internal/provider"
	"hb/internal/provider/lafish"
	"hb/internal/store"
	"hb/internal/ui"
)

const (
	defaultWatchInterval = 10 * time.Second
	minWatchInterval     = 4 * time.Second // lafish personal-token square limit is 20 req/min
	minClaimGap          = 2100 * time.Millisecond
	scheduleFireDelay    = 250 * time.Millisecond
)

// watchClient is the subset of lafish.Lafish used by `hb watch`, extracted for
// deterministic unit tests.
type watchClient interface {
	GetViewer(ctx context.Context, s auth.Session) (lafish.Viewer, error)
	ListSquare(ctx context.Context, s auth.Session, opts lafish.SquareOptions) (lafish.DiscoveryList, error)
	ClaimDirectOutcome(ctx context.Context, s auth.Session, id string) (lafish.ClaimOutcome, error)
}

type watchOptions struct {
	Interval   time.Duration
	NoClaim    bool
	NoRegister bool
	NoUpcoming bool
	Once       bool
	JSON       bool
	Notify     string // off | manual | all; "" is off
}

func newWatchCmd() *cobra.Command {
	opts := watchOptions{Interval: defaultWatchInterval}
	cmd := &cobra.Command{
		Use:   "watch",
		Short: "盯 lafish 红包广场，自动领取与定时报名",
		Long: `盯着 lafish（hb.lafi.sh）的红包广场，前台运行，按 Ctrl-C 退出。

默认对新出现的「无需口令、无需人机验证」红包自动处理：
- 普通直接领取红包：自动领取
- 限时开奖（定时开奖）红包：自动报名
- 即将开放（定时开放）红包：提前显示开放时间，到点自动领取或报名

边界与限制（代码强制）：
- 自动领取和报名只用个人令牌（hb login lafish --method token）：遵循发红包人的「允许用令牌领」开关，名单上照常显示令牌标记；只看广场不领时可用 --no-claim。
- 要求人机验证、口令或代码判定的红包一律不试、不过验证，只在终端给出红包链接。
- 轮询间隔不低于 4 秒（站点个人令牌广场限流为每分钟 20 次），并遵循账号提交冷却与 429 Retry-After。

系统通知（--notify）：要你自己动手的红包（口令、代码判定、人机验证）除了写在终端，还弹一条系统通知，
hb notify add 加过 ntfy 或 Bark 的也推一条；--notify=all 连自动领到和报上名的也弹。想一直开着，在 config.toml 里写：
[watch]
notify = "manual"
开始时广场上已有的只合并弹一条，之后每一轮最多逐个弹 3 条。`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			opts.JSON = flagJSON
			if !cmd.Flags().Changed("notify") {
				cfg, err := store.Load()
				if err != nil {
					return err
				}
				opts.Notify = cfg.Watch.Notify
			}
			if opts.Notify == "" {
				opts.Notify = notifyOff
			}
			if err := validNotify(opts.Notify); err != nil {
				return err
			}
			return runWatch(cmd, opts)
		},
	}
	cmd.Flags().DurationVar(&opts.Interval, "interval", defaultWatchInterval, "轮询广场的间隔（最小 4s，默认 10s）")
	cmd.Flags().BoolVar(&opts.NoClaim, "no-claim", false, "只盯广场提醒新红包，不自动领取或报名")
	cmd.Flags().BoolVar(&opts.NoRegister, "no-register", false, "不自动报名限时开奖红包（只领直接开抢的红包）")
	cmd.Flags().BoolVar(&opts.NoUpcoming, "no-upcoming", false, "不检查即将开放的定时红包")
	cmd.Flags().BoolVar(&opts.Once, "once", false, "只检查一轮当前广场就退出")
	cmd.Flags().StringVar(&opts.Notify, "notify", notifyOff, "系统通知：off | manual | all")
	cmd.Flags().Lookup("notify").NoOptDefVal = notifyManual
	return cmd
}

func runWatch(cmd *cobra.Command, opts watchOptions) error {
	if opts.Interval < minWatchInterval {
		return fmt.Errorf("--interval 不能小于 %s（lafish 个人令牌广场限流为每分钟 20 次）", minWatchInterval)
	}
	prof, err := profileName()
	if err != nil {
		return err
	}
	ses, err := loadSession(prof, "lafish")
	if err != nil {
		return fmt.Errorf("lafish 还没有登录：先运行 `hb login lafish --method token`（%w）", err)
	}
	if !opts.NoClaim && ses.Token == "" {
		return errors.New("自动领取与定时报名需要用个人令牌登录 lafish（遵循发红包人的「允许用令牌领」开关并在名单上标记令牌领取）：请运行 `hb login lafish --method token`，或加 `--no-claim` 只看广场不自动领")
	}
	p, err := provider.Get("lafish")
	if err != nil {
		return err
	}
	lf, ok := p.(*lafish.Lafish)
	if !ok {
		return errors.New("lafish provider unavailable")
	}
	w := newWatcher(lf, ses, opts, cmd.OutOrStdout())
	if opts.Notify != notifyOff {
		list, err := outlets(cmd.Context())
		if err != nil {
			w.emitWarn("notify_error", sanitizeText(err.Error(), 200))
		}
		if len(list) > 0 {
			w.notices = newNoticer(cmd.Context(), opts.Notify, list...)
			defer w.notices.close()
		}
	}
	err = w.run(cmd.Context())
	if err != nil && w.notices != nil {
		w.notices.put(notify.Message{Title: "hb watch 停了", Body: sanitizeText(err.Error(), 160)})
	}
	return err
}

type scheduledItem struct {
	card  lafish.DiscoveryCard
	dueAt time.Time // local clock time to fire
	fired bool
}

type watcher struct {
	client watchClient
	ses    auth.Session
	opts   watchOptions
	out    io.Writer
	ui     *ui.UI

	now   func() time.Time
	sleep func(ctx context.Context, d time.Duration) error

	viewer       lafish.Viewer
	serverOffset time.Duration // serverNow - localNow
	cooldownAt   time.Time     // earliest local time next claim/register may be sent
	pauseUntil   time.Time     // rate-limit / token-paused backoff until local time

	done         map[string]bool           // terminal packets already handled
	retried      map[string]bool           // packets retried once after transient 429
	pausedSeen   map[string]bool           // packets already announced as merchant-funds-paused
	upcomingSeen map[string]string         // packet id -> scheduledOpenAt string already announced
	scheduled    map[string]*scheduledItem // upcoming direct packets awaiting open time

	claimedCount    int
	registeredCount int

	notices *noticer // nil: no desktop notifications
}

func newWatcher(client watchClient, ses auth.Session, opts watchOptions, out io.Writer) *watcher {
	return &watcher{
		client:       client,
		ses:          ses,
		opts:         opts,
		out:          out,
		ui:           ui.For(out),
		now:          time.Now,
		sleep:        sleepCtx,
		done:         map[string]bool{},
		retried:      map[string]bool{},
		pausedSeen:   map[string]bool{},
		upcomingSeen: map[string]string{},
		scheduled:    map[string]*scheduledItem{},
	}
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (w *watcher) updateCooldown(ac *lafish.AttemptCooldown) {
	if ac == nil || ac.ServerTime <= 0 {
		return
	}
	now := w.now()
	w.serverOffset = time.UnixMilli(ac.ServerTime).Sub(now)
	if ac.NextAllowedAt > ac.ServerTime {
		wait := time.Duration(ac.NextAllowedAt-ac.ServerTime)*time.Millisecond + 100*time.Millisecond
		if until := now.Add(wait); until.After(w.cooldownAt) {
			w.cooldownAt = until
		}
	}
}

func (w *watcher) localTimeOfServer(serverTime time.Time) time.Time {
	return serverTime.Add(-w.serverOffset)
}

func (w *watcher) run(ctx context.Context) error {
	viewer, err := w.client.GetViewer(ctx, w.ses)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return nil
		}
		return err
	}
	w.viewer = viewer
	w.updateCooldown(viewer.AttemptCooldown)
	w.emitStarted()

	upcomingEvery := max(1, int((60*time.Second)/w.opts.Interval))
	tick := 0

	for {
		if ctx.Err() != nil {
			w.emitStopped()
			return nil
		}

		// Fire any scheduled-opening packets whose open time has arrived.
		followUpSoon, err := w.fireDueScheduled(ctx)
		if err != nil {
			if errors.Is(err, context.Canceled) {
				w.emitStopped()
				return nil
			}
			return err
		}

		if err := w.pollActive(ctx, tick == 0); err != nil {
			if errors.Is(err, context.Canceled) {
				w.emitStopped()
				return nil
			}
			return err
		}

		if !w.opts.NoUpcoming && tick%upcomingEvery == 0 && w.now().After(w.pauseUntil) {
			if err := w.pollUpcoming(ctx); err != nil {
				if errors.Is(err, context.Canceled) {
					w.emitStopped()
					return nil
				}
				return err
			}
		}

		w.endNoticeRound()
		tick++
		if w.opts.Once {
			w.emitStopped()
			return nil
		}

		wait := w.nextWait(followUpSoon)
		if err := w.sleep(ctx, wait); err != nil {
			w.emitStopped()
			return nil
		}
	}
}

func (w *watcher) nextWait(followUpSoon bool) time.Duration {
	now := w.now()
	nextPoll := now.Add(w.opts.Interval)
	if followUpSoon {
		// A scheduled packet answered "draft" right at its open mark: re-check
		// active once after the minimum square interval.
		if soon := now.Add(minWatchInterval); soon.Before(nextPoll) {
			nextPoll = soon
		}
	}
	if w.pauseUntil.After(nextPoll) {
		nextPoll = w.pauseUntil
	}
	// Wake early if a scheduled packet opens before the next square poll.
	for _, item := range w.scheduled {
		if item.fired || w.done[item.card.ID] {
			continue
		}
		due := item.dueAt
		if w.pauseUntil.After(due) {
			due = w.pauseUntil
		}
		if due.Before(nextPoll) {
			nextPoll = due
		}
	}
	if d := nextPoll.Sub(now); d > 0 {
		return d
	}
	return 0
}

func (w *watcher) pollActive(ctx context.Context, initial bool) error {
	if now := w.now(); now.Before(w.pauseUntil) {
		return nil
	}
	list, err := w.client.ListSquare(ctx, w.ses, lafish.SquareOptions{Status: "active", Type: "all"})
	if err != nil {
		return w.handlePollError("广场", err)
	}

	// Process oldest-first so new packets appear in chronological order.
	for i := len(list.Items) - 1; i >= 0; i-- {
		card := list.Items[i]
		if w.done[card.ID] {
			continue
		}
		alreadyMine := card.MyClaim != nil || card.MyRegistration != nil
		openNow := card.Status == "active" && card.HasRemaining()
		if initial && (alreadyMine || !openNow) {
			w.done[card.ID] = true
			continue
		}
		if alreadyMine {
			w.done[card.ID] = true
			continue
		}
		if !openNow {
			w.done[card.ID] = true
			continue
		}
		if err := w.handleCard(ctx, card); err != nil {
			return err
		}
		if w.now().Before(w.pauseUntil) {
			break
		}
	}
	return nil
}

func (w *watcher) pollUpcoming(ctx context.Context) error {
	list, err := w.client.ListSquare(ctx, w.ses, lafish.SquareOptions{Status: "upcoming", Type: "all"})
	if err != nil {
		return w.handlePollError("即将开放栏", err)
	}

	liveIDs := make(map[string]bool, len(list.Items))
	// Upcoming items are already ordered nearest scheduledOpenAt first by the API.
	for _, card := range list.Items {
		liveIDs[card.ID] = true
		if w.done[card.ID] {
			continue
		}
		openAt, err := time.Parse(time.RFC3339, card.ScheduledOpenAt)
		if err != nil {
			continue
		}
		localDue := w.localTimeOfServer(openAt).Add(scheduleFireDelay)
		eligible := w.canAutoAct(card)

		if prev, seen := w.upcomingSeen[card.ID]; !seen || prev != card.ScheduledOpenAt {
			w.upcomingSeen[card.ID] = card.ScheduledOpenAt
			w.emitUpcoming(card, openAt, eligible)
		}
		if eligible {
			if existing, ok := w.scheduled[card.ID]; ok {
				existing.card = card
				if existing.dueAt != localDue {
					existing.dueAt = localDue
					existing.fired = false
				}
			} else {
				w.scheduled[card.ID] = &scheduledItem{card: card, dueAt: localDue}
			}
		} else {
			delete(w.scheduled, card.ID)
		}
	}

	// Drop upcoming schedules that were cancelled before their open time.
	now := w.now()
	for id, item := range w.scheduled {
		if !liveIDs[id] && now.Before(item.dueAt.Add(-time.Second)) {
			delete(w.scheduled, id)
		}
	}
	return nil
}

func (w *watcher) fireDueScheduled(ctx context.Context) (followUpSoon bool, err error) {
	now := w.now()
	if now.Before(w.pauseUntil) {
		return false, nil
	}
	var due []*scheduledItem
	for id, item := range w.scheduled {
		if item.fired || w.done[id] || now.Before(item.dueAt) {
			continue
		}
		due = append(due, item)
	}
	slices.SortFunc(due, func(a, b *scheduledItem) int {
		if c := a.dueAt.Compare(b.dueAt); c != 0 {
			return c
		}
		return strings.Compare(a.card.ID, b.card.ID)
	})
	for _, item := range due {
		item.fired = true
		delete(w.scheduled, item.card.ID)
		stillDraft, err := w.executeClaimOrRegister(ctx, item.card, true)
		if err != nil {
			return false, err
		}
		if stillDraft {
			followUpSoon = true
		}
		if w.now().Before(w.pauseUntil) {
			break
		}
	}
	return followUpSoon, nil
}

func (w *watcher) canAutoAct(card lafish.DiscoveryCard) bool {
	if w.opts.NoClaim {
		return false
	}
	if card.IsTimedDraw() && w.opts.NoRegister {
		return false
	}
	if card.ParticipationMode != "direct" || card.HumanCheck {
		return false
	}
	if card.Author.ID != "" && card.Author.ID == w.viewer.ID {
		return false
	}
	return card.ScopeAllows(w.viewer)
}

func (w *watcher) handleCard(ctx context.Context, card lafish.DiscoveryCard) error {
	isDraw := card.IsTimedDraw()
	verb := "领取"
	if isDraw {
		verb = "报名"
	}

	switch {
	case card.ParticipationMode != "direct":
		w.emitManualPacket(card, modeLabel(card))
		w.done[card.ID] = true
		return nil
	case card.Author.ID != "" && card.Author.ID == w.viewer.ID:
		w.emitSkipped(card, "自己发的红包，跳过")
		w.done[card.ID] = true
		return nil
	case card.HumanCheck:
		w.emitManualPacket(card, fmt.Sprintf("需要%s，hb 不替你过，请到网页%s", humanCheckLabel(card.HumanCheckMethod), verb))
		w.done[card.ID] = true
		return nil
	case !card.ScopeAllows(w.viewer):
		scope := card.ScopeSummary()
		if scope == "" {
			scope = "不在" + verb + "范围"
		}
		w.emitSkipped(card, scope+"，跳过")
		w.done[card.ID] = true
		return nil
	case card.FundsPaused != nil:
		if !w.pausedSeen[card.ID] {
			w.pausedSeen[card.ID] = true
			w.emitWarnPacket(card, "funds_paused", "作者 LDC 商户余额不足，暂停"+verb+"（余额补足恢复后将自动继续）")
		}
		return nil
	case w.opts.NoClaim || (isDraw && w.opts.NoRegister):
		note := "可直接领取"
		if isDraw {
			note = "可报名定时开奖"
		}
		w.emitAvailable(card, note)
		w.done[card.ID] = true
		return nil
	}
	delete(w.pausedSeen, card.ID)

	_, err := w.executeClaimOrRegister(ctx, card, false)
	return err
}

func (w *watcher) executeClaimOrRegister(ctx context.Context, card lafish.DiscoveryCard, fromSchedule bool) (stillDraft bool, err error) {
	if wait := w.cooldownAt.Sub(w.now()); wait > 0 {
		if err := w.sleep(ctx, wait); err != nil {
			return false, err
		}
	}

	sentAt := w.now()
	out, err := w.client.ClaimDirectOutcome(ctx, w.ses, card.ID)
	w.cooldownAt = w.now().Add(minClaimGap)
	if err != nil {
		return false, w.handleClaimError(card, sentAt, err)
	}
	w.updateCooldown(out.AttemptCooldown)

	switch out.Result {
	case "claimed":
		w.claimedCount++
		w.done[card.ID] = true
		amt := ""
		if out.Claim != nil {
			amt = sanitizeText(out.Claim.Amount, 32)
		}
		w.emitClaimed(card, amt)
	case "already_claimed":
		w.done[card.ID] = true
		w.emitSkipped(card, "已经领过")
	case "registered":
		w.registeredCount++
		w.done[card.ID] = true
		drawAt := card.DeadlineAt
		if out.Registration != nil && out.Registration.DrawAt != "" {
			drawAt = out.Registration.DrawAt
		}
		w.emitRegistered(card, drawAt)
	case "already_registered":
		w.done[card.ID] = true
		w.emitSkipped(card, "已经报名过")
	case "draft":
		if fromSchedule {
			return true, nil
		}
	case "ended", "archived", "cancelled":
		w.done[card.ID] = true
		w.emitSkipped(card, "红包已领完或已结束")
	default:
		w.done[card.ID] = true
		w.emitSkipped(card, "结果："+sanitizeText(out.Result, 30))
	}
	return false, nil
}

func (w *watcher) handlePollError(where string, err error) error {
	if errors.Is(err, context.Canceled) {
		return err
	}
	var rl *httpx.RateLimitedError
	if errors.As(err, &rl) {
		wait := max(rl.RetryAfter, minWatchInterval)
		w.pauseUntil = w.now().Add(wait)
		w.emitWarn("rate_limited", fmt.Sprintf("%s请求过于频繁（HTTP 429），等待 %s 后继续", where, wait.Round(time.Second)))
		return nil
	}
	var ae *lafish.APIError
	if errors.As(err, &ae) {
		if ae.Code == "INVALID_PERSONAL_TOKEN" || ae.Status == 401 {
			return ae
		}
		if ae.Code == "PERSONAL_TOKENS_PAUSED" {
			w.pauseUntil = w.now().Add(time.Minute)
			w.emitWarn("tokens_paused", ae.Error()+"（等待 1 分钟后再试）")
			return nil
		}
	}
	w.emitWarn("poll_error", fmt.Sprintf("读取%s失败：%v", where, sanitizeText(err.Error(), 160)))
	return nil
}

func (w *watcher) handleClaimError(card lafish.DiscoveryCard, _ time.Time, err error) error {
	if errors.Is(err, context.Canceled) {
		return err
	}
	var rl *httpx.RateLimitedError
	if errors.As(err, &rl) {
		wait := max(rl.RetryAfter, 5*time.Second)
		w.pauseUntil = w.now().Add(wait)
		if w.retried[card.ID] {
			w.done[card.ID] = true
			w.emitWarnPacket(card, "rate_limited", fmt.Sprintf("提交再次受限（HTTP 429），放弃重试，等待 %s", wait.Round(time.Second)))
		} else {
			w.retried[card.ID] = true
			w.emitWarnPacket(card, "rate_limited", fmt.Sprintf("提交触发限流或冷却（HTTP 429），等待 %s 后重试一次", wait.Round(time.Second)))
		}
		return nil
	}
	var ae *lafish.APIError
	if errors.As(err, &ae) {
		switch ae.Code {
		case "INVALID_PERSONAL_TOKEN":
			return ae
		case "PERSONAL_TOKENS_PAUSED":
			w.pauseUntil = w.now().Add(time.Minute)
			w.done[card.ID] = true
			w.emitWarnPacket(card, "tokens_paused", "站长暂时关了个人令牌，请在网页上操作")
			return nil
		case "HUMAN_CHECK_REQUIRED":
			w.done[card.ID] = true
			w.emitManualPacket(card, "需要人机验证，hb 不替你过，请到网页处理")
			return nil
		case "TOKEN_CLAIMS_OFF":
			w.done[card.ID] = true
			w.emitManualPacket(card, "发红包的人关了「允许用令牌领」，请到网页处理")
			return nil
		case "NOT_IN_SCOPE":
			w.done[card.ID] = true
			w.emitSkipped(card, "不在领取或报名范围")
			return nil
		case "MERCHANT_FUNDS_PAUSED":
			if !w.pausedSeen[card.ID] {
				w.pausedSeen[card.ID] = true
				w.emitWarnPacket(card, "funds_paused", "作者 LDC 商户余额不足，暂停中（余额补足恢复后将自动继续）")
			}
			return nil
		case "CLAIM_RATE_LIMITED":
			wait := max(ae.RetryAfter, 3*time.Second)
			w.pauseUntil = w.now().Add(wait)
			if w.retried[card.ID] {
				w.done[card.ID] = true
			} else {
				w.retried[card.ID] = true
			}
			w.emitWarnPacket(card, "rate_limited", fmt.Sprintf("提交冷却中，等待 %s", wait.Round(time.Second)))
			return nil
		}
		if ae.Status == 401 {
			return ae
		}
	}
	w.done[card.ID] = true
	w.emitWarnPacket(card, "claim_error", fmt.Sprintf("提交失败：%s", sanitizeText(err.Error(), 160)))
	return nil
}

// ---- formatting & output ----

var ansiEscapeRe = regexp.MustCompile(`\x1b(?:\[[0-9;?]*[ -/]*[@-~]|\][^\x07\x1b]*(?:\x07|\x1b\\))`)

func humanCheckLabel(method string) string {
	switch strings.ToLower(strings.TrimSpace(method)) {
	case "turnstile":
		return " Turnstile 人机验证"
	case "cap":
		return " Cap 人机验证"
	case "":
		return "人机验证"
	default:
		return " " + sanitizeText(method, 20) + " 人机验证"
	}
}

func sanitizeText(s string, maxRunes int) string {
	s = ansiEscapeRe.ReplaceAllString(s, " ")
	var b strings.Builder
	space := false
	for _, r := range s {
		if unicode.IsSpace(r) || unicode.IsControl(r) || r == '\u200b' || r == '\u2028' || r == '\u2029' || r == '\ufeff' {
			space = true
			continue
		}
		if space && b.Len() > 0 {
			b.WriteByte(' ')
		}
		space = false
		b.WriteRune(r)
	}
	out := b.String()
	if maxRunes > 0 && utf8.RuneCountInString(out) > maxRunes {
		out = string([]rune(out)[:maxRunes]) + "…"
	}
	return out
}

func modeLabel(c lafish.DiscoveryCard) string {
	switch c.ParticipationMode {
	case "password":
		if c.IsTimedDraw() {
			return "口令定时红包（需输入口令报名）"
		}
		return "口令红包（需输入口令领取）"
	case "code":
		if strings.Contains(strings.ToLower(c.PageURL()), knownKddbHost) {
			return "矿洞夺宝（用 `hb kddb` 玩）"
		}
		return "代码判定红包（需在网页或 `hb play` 参与）"
	default:
		return "非直接领取红包"
	}
}

func cardSummary(c lafish.DiscoveryCard) string {
	var parts []string
	if c.IsTimedDraw() {
		parts = append(parts, "限时开奖")
	} else if c.Reward != nil {
		switch c.Reward.Mode {
		case "fixed":
			parts = append(parts, "均分")
		case "random":
			parts = append(parts, "拼手气")
		case "custom":
			parts = append(parts, "自定义")
		case "code":
			parts = append(parts, "代码判定")
		}
	}
	unit := sanitizeText(c.Unit(), 16)
	if c.Reward != nil {
		switch {
		case c.Reward.TotalAmount != "":
			parts = append(parts, "总额 "+sanitizeText(c.Reward.TotalAmount, 24)+" "+unit)
		case c.Reward.UnitAmount != "":
			parts = append(parts, "每份 "+sanitizeText(c.Reward.UnitAmount, 24)+" "+unit)
		}
	}
	switch {
	case c.IsTimedDraw() && c.Draw != nil && c.Draw.RegisteredCount != nil:
		if c.Draw.ParticipantLimit != nil {
			parts = append(parts, fmt.Sprintf("已报名 %d/%d", *c.Draw.RegisteredCount, *c.Draw.ParticipantLimit))
		} else {
			parts = append(parts, fmt.Sprintf("已报名 %d 人", *c.Draw.RegisteredCount))
		}
	case c.Quantity.Mode == "exact" && c.Quantity.Total > 0:
		parts = append(parts, fmt.Sprintf("剩 %d/%d 份", c.Quantity.Remaining, c.Quantity.Total))
	case c.Quantity.Mode == "fuzzy":
		if label := fuzzyLevelText(c.Quantity.Level); label != "" {
			parts = append(parts, label)
		}
	case c.Quantity.Mode == "pool" && c.Quantity.Left != "":
		parts = append(parts, "奖池剩 "+sanitizeText(c.Quantity.Left, 24)+" "+unit)
	}
	return strings.Join(parts, " · ")
}

func fuzzyLevelText(level string) string {
	switch level {
	case "plenty":
		return "余量充足"
	case "limited":
		return "余量有限"
	case "low":
		return "余量少量"
	case "empty":
		return "已领完"
	default:
		return ""
	}
}

func formatISO(iso string) string {
	if t, err := time.Parse(time.RFC3339, iso); err == nil {
		return t.Local().Format("01-02 15:04:05")
	}
	return sanitizeText(iso, 32)
}

func (w *watcher) ts() string {
	return w.now().Local().Format("15:04:05")
}

func (w *watcher) writeEvent(ev map[string]any) {
	ev["time"] = w.now().UTC().Format(time.RFC3339)
	b, _ := json.Marshal(ev)
	fmt.Fprintln(w.out, string(b))
}

func (w *watcher) emitStarted() {
	user := sanitizeText(w.viewer.Username, 40)
	if w.opts.JSON {
		ev := map[string]any{
			"event":        "started",
			"username":     user,
			"interval_sec": w.opts.Interval.Seconds(),
			"auto_claim":   !w.opts.NoClaim,
			"auto_reg":     !w.opts.NoClaim && !w.opts.NoRegister,
		}
		if w.viewer.TrustLevel != nil {
			ev["trust_level"] = *w.viewer.TrustLevel
		}
		w.writeEvent(ev)
		return
	}
	lv := ""
	if w.viewer.TrustLevel != nil {
		lv = fmt.Sprintf(" · Lv%d", *w.viewer.TrustLevel)
	}
	mode := "自动领取 + 定时报名"
	switch {
	case w.opts.NoClaim:
		mode = "仅提醒（--no-claim）"
	case w.opts.NoRegister:
		mode = "自动领取（不自动报名限时开奖）"
	}
	fmt.Fprintf(w.out, "%s 已登录 %s%s · %s · 每 %s 刷新广场（Ctrl-C 停止）\n",
		w.ui.Dim("["+w.ts()+"]"), w.ui.Accent("@"+user), w.ui.Dim(lv), w.ui.Good(mode), w.opts.Interval)
}

func (w *watcher) emitStopped() {
	if w.opts.JSON {
		w.writeEvent(map[string]any{
			"event":      "stopped",
			"claimed":    w.claimedCount,
			"registered": w.registeredCount,
		})
		return
	}
	if w.opts.Once {
		return
	}
	fmt.Fprintf(w.out, "%s 已停止盯盘（本次已领取 %d 个，已报名 %d 个）\n",
		w.ui.Dim("["+w.ts()+"]"), w.claimedCount, w.registeredCount)
}

func (w *watcher) emitClaimed(c lafish.DiscoveryCard, amount string) {
	title := sanitizeText(c.Title, 80)
	author := sanitizeText(c.Author.Username, 40)
	unit := sanitizeText(c.Unit(), 16)
	link := c.Link()
	prize := "已领取"
	if amount != "" {
		prize = fmt.Sprintf("已领取 %s %s", amount, unit)
	}
	w.noticeDone(c, prize)
	if w.opts.JSON {
		w.writeEvent(map[string]any{
			"event":  "claimed",
			"id":     c.ID,
			"title":  title,
			"author": author,
			"amount": amount,
			"unit":   unit,
			"link":   link,
		})
		return
	}
	fmt.Fprintf(w.out, "%s %s %s  %s %s\n    %s\n",
		w.ui.Dim("["+w.ts()+"]"), w.ui.Mark(true), w.ui.Good(prize),
		w.ui.Bold(title), w.ui.Dim("来自 @"+author), w.ui.Link(link))
}

func (w *watcher) emitRegistered(c lafish.DiscoveryCard, drawAt string) {
	w.noticeDone(c, "已报名定时开奖")
	title := sanitizeText(c.Title, 80)
	author := sanitizeText(c.Author.Username, 40)
	link := c.Link()
	if w.opts.JSON {
		w.writeEvent(map[string]any{
			"event":   "registered",
			"id":      c.ID,
			"title":   title,
			"author":  author,
			"draw_at": drawAt,
			"link":    link,
		})
		return
	}
	extra := "来自 @" + author
	if sum := cardSummary(c); sum != "" {
		extra += " · " + sum
	}
	if drawAt != "" {
		extra += " · 开奖 " + formatISO(drawAt)
	}
	fmt.Fprintf(w.out, "%s %s %s  %s %s\n    %s\n",
		w.ui.Dim("["+w.ts()+"]"), w.ui.Mark(true), w.ui.Good("已报名定时开奖"),
		w.ui.Bold(title), w.ui.Dim(extra), w.ui.Link(link))
}

func (w *watcher) emitUpcoming(c lafish.DiscoveryCard, openAt time.Time, willAuto bool) {
	title := sanitizeText(c.Title, 80)
	author := sanitizeText(c.Author.Username, 40)
	link := c.Link()
	if w.opts.JSON {
		w.writeEvent(map[string]any{
			"event":             "upcoming",
			"id":                c.ID,
			"title":             title,
			"author":            author,
			"scheduled_open_at": c.ScheduledOpenAt,
			"will_auto":         willAuto,
			"timed_draw":        c.IsTimedDraw(),
			"link":              link,
		})
		return
	}
	plan := "到点需手动参与"
	if willAuto {
		if c.IsTimedDraw() {
			plan = "到点将自动报名"
		} else {
			plan = "到点将自动领取"
		}
	}
	extra := "来自 @" + author
	if sum := cardSummary(c); sum != "" {
		extra += " · " + sum
	}
	fmt.Fprintf(w.out, "%s %s %s  %s %s\n    %s\n",
		w.ui.Dim("["+w.ts()+"]"), w.ui.Accent("⏰"),
		w.ui.Accent(fmt.Sprintf("即将开放（%s · %s）", openAt.Local().Format("01-02 15:04:05"), plan)),
		w.ui.Bold(title), w.ui.Dim(extra), w.ui.Link(link))
}

func (w *watcher) emitAvailable(c lafish.DiscoveryCard, note string) {
	w.noticeManual(c, note)
	title := sanitizeText(c.Title, 80)
	author := sanitizeText(c.Author.Username, 40)
	link := c.Link()
	if w.opts.JSON {
		w.writeEvent(map[string]any{
			"event":      "available",
			"id":         c.ID,
			"title":      title,
			"author":     author,
			"timed_draw": c.IsTimedDraw(),
			"note":       note,
			"link":       link,
		})
		return
	}
	extra := "来自 @" + author
	if sum := cardSummary(c); sum != "" {
		extra += " · " + sum
	}
	fmt.Fprintf(w.out, "%s %s %s  %s %s\n    %s\n",
		w.ui.Dim("["+w.ts()+"]"), w.ui.Good("•"), w.ui.Good(note),
		w.ui.Bold(title), w.ui.Dim(extra), w.ui.Link(link))
}

func (w *watcher) emitManualPacket(c lafish.DiscoveryCard, reason string) {
	w.noticeManual(c, reason)
	title := sanitizeText(c.Title, 80)
	author := sanitizeText(c.Author.Username, 40)
	link := c.Link()
	if w.opts.JSON {
		w.writeEvent(map[string]any{
			"event":  "manual",
			"id":     c.ID,
			"title":  title,
			"author": author,
			"mode":   c.ParticipationMode,
			"reason": reason,
			"link":   link,
		})
		return
	}
	extra := "来自 @" + author
	if sum := cardSummary(c); sum != "" {
		extra += " · " + sum
	}
	fmt.Fprintf(w.out, "%s %s %s  %s\n    %s  %s\n",
		w.ui.Dim("["+w.ts()+"]"), w.ui.Warn("!"), w.ui.Bold(title), w.ui.Dim(extra),
		w.ui.Warn(reason), w.ui.Link(link))
}

func (w *watcher) emitSkipped(c lafish.DiscoveryCard, reason string) {
	title := sanitizeText(c.Title, 80)
	author := sanitizeText(c.Author.Username, 40)
	if w.opts.JSON {
		w.writeEvent(map[string]any{
			"event":  "skipped",
			"id":     c.ID,
			"title":  title,
			"author": author,
			"reason": reason,
			"link":   c.Link(),
		})
		return
	}
	fmt.Fprintf(w.out, "%s %s %s %s\n",
		w.ui.Dim("["+w.ts()+"]"), w.ui.Dim("-"), w.ui.Dim(title+"（@"+author+"）"), w.ui.Dim(reason))
}

func (w *watcher) emitWarn(kind, msg string) {
	if w.opts.JSON {
		w.writeEvent(map[string]any{"event": kind, "message": msg})
		return
	}
	fmt.Fprintf(w.out, "%s %s %s\n", w.ui.Dim("["+w.ts()+"]"), w.ui.Warn("!"), w.ui.Warn(msg))
}

func (w *watcher) emitWarnPacket(c lafish.DiscoveryCard, kind, msg string) {
	title := sanitizeText(c.Title, 80)
	link := c.Link()
	if w.opts.JSON {
		w.writeEvent(map[string]any{
			"event":   kind,
			"id":      c.ID,
			"title":   title,
			"message": msg,
			"link":    link,
		})
		return
	}
	fmt.Fprintf(w.out, "%s %s %s · %s\n    %s\n",
		w.ui.Dim("["+w.ts()+"]"), w.ui.Warn("!"), w.ui.Bold(title), w.ui.Warn(msg), w.ui.Link(link))
}
