package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"hb/internal/auth"
	"hb/internal/provider"
	"hb/internal/provider/drip"
	"hb/internal/ui"
)

// hb drip: drip.abnt.it. Looking needs no login; the balance and a claim do.
// One command is one claim, asked for by a person; nothing here loops.

func newDripCmd() *cobra.Command {
	c := &cobra.Command{
		Use:   "drip",
		Short: "Drip 红包（drip.abnt.it）",
		Long: "看、领和发 Drip（drip.abnt.it）的红包。广场、红包信息、按帖子或口令查找都不用登录；\n" +
			"看雨额、领取和发红包要先运行 `hb login drip`。\n" +
			"领取一次只领一个，你确认后提交一次，失败不会自动重试。转入和转出请到网页上。\n" +
			"看我发的和领到的、提前结束、加口令、补发和转账要用网页登录的 cookie，令牌做不了。",
	}
	list := func(use, short, empty string, args cobra.PositionalArgs, get func(context.Context, *drip.Drip, []string) ([]drip.Card, error)) *cobra.Command {
		return &cobra.Command{
			Use: use, Short: short, Args: args,
			RunE: func(cmd *cobra.Command, args []string) error {
				d, err := dripSite()
				if err != nil {
					return err
				}
				items, err := get(cmd.Context(), d, args)
				if err != nil {
					return err
				}
				return writeDripCards(cmd.OutOrStdout(), items, empty)
			},
		}
	}
	var by string
	square := list("square", "看 Drip 的公开红包广场", "现在没有能看的红包", cobra.NoArgs,
		func(ctx context.Context, d *drip.Drip, _ []string) ([]drip.Card, error) { return d.Square(ctx, by) })
	square.Long = "看 Drip 的公开红包广场。每个人只列一个，最多 30 人；同一个人还有别的能领时会写出还有几个，用 --by 看全部。"
	square.Flags().StringVar(&by, "by", "", "只看这个用户名发的、还能领的红包（最多 100 个）")
	square.PreRunE = func(cmd *cobra.Command, _ []string) error {
		if by = strings.TrimPrefix(strings.TrimSpace(by), "@"); by == "" && cmd.Flags().Changed("by") {
			return errors.New("--by 后面要写用户名")
		}
		return nil
	}
	topic := list("topic <帖子链接|编号>", "看一个 LINUX DO 帖子里的 Drip 红包", "这个帖子里没有 Drip 红包", cobra.ExactArgs(1),
		func(ctx context.Context, d *drip.Drip, args []string) ([]drip.Card, error) {
			id, err := drip.ParseTopic(args[0])
			if err != nil {
				return nil, err
			}
			return d.Topic(ctx, id)
		})
	find := list("find <口令>", "查一个口令能开哪些红包（不会领取）", "没有用这个口令的红包", cobra.ExactArgs(1),
		func(ctx context.Context, d *drip.Drip, args []string) ([]drip.Card, error) {
			pw, err := dripPassword(args[0])
			if err != nil {
				return nil, err
			}
			return d.Find(ctx, pw)
		})
	show := &cobra.Command{
		Use: "show <红包链接|编号>", Short: "看一个红包：还剩多少，谁领到了", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			code, err := drip.ParseRef(args[0])
			if err != nil {
				return err
			}
			d, s, err := openDrip()
			if err != nil && !errors.Is(err, auth.ErrNoSession) {
				return err
			}
			p, err := d.GetPacket(cmd.Context(), s, code)
			if err != nil {
				return err
			}
			if flagJSON {
				return writeJSON(cmd.OutOrStdout(), p)
			}
			writeDripPacket(cmd.OutOrStdout(), p, true)
			return nil
		},
	}
	var code string
	var yes bool
	claim := &cobra.Command{
		Use: "claim <红包链接|编号>", Short: "领一个 Drip 红包", Args: cobra.ExactArgs(1),
		Long: "领一个 Drip 红包。先显示红包的信息，你确认后提交一次；口令红包用 --code 给出口令。\n" +
			"失败不会自动重试。没收到答复时会提醒你先看结果，不要直接再领。",
		RunE: func(cmd *cobra.Command, args []string) error {
			ref, err := drip.ParseRef(args[0])
			if err != nil {
				return err
			}
			return runDripClaim(cmd, ref, code, yes)
		},
	}
	claim.Flags().StringVar(&code, "code", "", "这个红包的口令（口令红包）")
	claim.Flags().BoolVarP(&yes, "yes", "y", false, "不再询问，直接提交（不是终端时必须给）")
	balance := &cobra.Command{
		Use: "balance", Short: "我的雨额", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			d, s, err := openDrip()
			if err != nil {
				return err
			}
			m, err := d.GetMe(cmd.Context(), s)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if flagJSON {
				return writeJSON(out, m)
			}
			u := ui.For(out)
			fmt.Fprintf(out, "%s %s\n", u.Accent(m.User.Username), u.Good(m.Balance+" 雨额"))
			if m.Held != nil {
				fmt.Fprintln(out, u.Warn("其中 "+*m.Held+" 因为别人的争议冻结了，详情见 "+drip.Base+"/wallet"))
			}
			if m.Owed != nil {
				fmt.Fprintln(out, u.Warn("有争议没还清，还差 "+*m.Owed+"，还清前不能发红包和转出"))
			}
			if t := m.Token; t != nil && t.Send && t.Limit != nil {
				fmt.Fprintln(out, u.Dim("这个令牌今天发了 "+t.SentToday+"，每日上限 "+*t.Limit))
			}
			return nil
		},
	}
	records := &cobra.Command{
		Use: "records", Short: "我的雨额流水（最近 50 条）", Args: cobra.NoArgs,
		Long: "我的雨额流水，最近 50 条。LDC 和三方积分的红包由发红包的人直接付给你，不经过雨额，所以不在这里。\n流水要用网页登录的 cookie，令牌看不了。",
		RunE: func(cmd *cobra.Command, _ []string) error {
			d, s, err := openDrip()
			if err != nil {
				return err
			}
			items, err := d.Ledger(cmd.Context(), s)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if flagJSON {
				return writeJSON(out, map[string]any{"count": len(items), "items": items})
			}
			if len(items) == 0 {
				fmt.Fprintln(out, "还没有流水")
			}
			u := ui.For(out)
			for _, e := range items {
				amount := u.Good("+" + e.Delta)
				if strings.HasPrefix(e.Delta, "-") {
					amount = e.Delta
				}
				about := ""
				if e.Title != nil {
					about = sanitizeText(*e.Title, 60)
				} else if e.Note != nil {
					about = sanitizeText(*e.Note, 100)
				}
				fmt.Fprintf(out, "%s %s %s  %s %s\n", u.Dim(when(e.At.UnixMilli())), dripKind(e.Kind), amount, u.Dim("余 "+e.After), about)
			}
			return nil
		},
	}
	c.AddCommand(square, show, topic, find, claim, balance, records, newDripSendCmd(),
		newDripMineCmd("sent", "我发的 Drip 红包", false), newDripMineCmd("got", "我领到的 Drip 红包", true), newDripLiveCmd(),
		newDripCloseCmd(), newDripAddCodeCmd(), newDripPayoutCmd(), newDripChecksCmd(), newDripPointsCmd(), newDripTransferCmd())
	return c
}

func dripSite() (*drip.Drip, error) {
	p, err := provider.Get("drip")
	if err != nil {
		return nil, err
	}
	d, ok := p.(*drip.Drip)
	if !ok {
		return nil, errors.New("drip provider unavailable")
	}
	return d, nil
}

// openDrip is the site with the saved login. Without one the site still comes
// back, next to auth.ErrNoSession: anyone may look.
func openDrip() (*drip.Drip, auth.Session, error) {
	d, err := dripSite()
	if err != nil {
		return nil, auth.Session{}, err
	}
	prof, err := profileName()
	if err != nil {
		return d, auth.Session{}, err
	}
	s, err := loadSession(prof, "drip")
	if errors.Is(err, auth.ErrNoSession) {
		err = fmt.Errorf("还没有登录 Drip，运行 `hb login drip`（%w）", err)
	}
	return d, s, err
}

func dripPassword(s string) (string, error) {
	s = strings.TrimSpace(s)
	if n := len([]rune(s)); n < 1 || n > 64 {
		return "", errors.New("口令不能是空的，也不能超过 64 个字")
	}
	return s, nil
}

func runDripClaim(cmd *cobra.Command, code, password string, yes bool) error {
	if cmd.Flags().Changed("code") {
		var err error
		if password, err = dripPassword(password); err != nil {
			return err
		}
	}
	d, s, err := openDrip()
	if err != nil {
		return err
	}
	ctx := cmd.Context()
	// A cookie that has run out is told now, not by a claim.
	if _, err := d.GetMe(ctx, s); err != nil {
		return err
	}
	p, err := d.GetPacket(ctx, s, code)
	if err != nil {
		return err
	}
	out := cmd.OutOrStdout()
	if !flagJSON {
		writeDripPacket(out, p, false)
	}
	if err := dripClaimable(p, password != "", s.Token != "", time.Now()); err != nil {
		return err
	}
	if err := confirm(fmt.Sprintf("领取「%s」？", sanitizeText(p.Title, 60)), yes); err != nil {
		return err
	}
	r, err := d.Claim(ctx, s, code, password)
	if errors.Is(err, drip.ErrUnclear) {
		return fmt.Errorf("%w。先运行 `hb drip show %s` 看有没有领到，不要直接再领", err, code)
	}
	if err != nil {
		return err
	}
	if flagJSON {
		return writeJSON(out, r)
	}
	u := ui.For(out)
	fmt.Fprintf(out, "%s %s\n", u.Mark(true), u.Good("领到了 "+r.Amount+" "+dripPacketUnit(p)))
	if p.Currency != "drip" {
		fmt.Fprintln(out, dripPay(r.Pay, p))
	} else if r.Balance != "" {
		fmt.Fprintln(out, u.Dim("现在有 "+r.Balance+" 雨额"))
	}
	return nil
}

// dripClaimable refuses, before anything is sent, a claim that cannot work.
// The opening time is left to the site: this computer's clock may be off.
func dripClaimable(p drip.Packet, withCode, byToken bool, now time.Time) error {
	switch {
	case p.Kind == "code":
		return errors.New("这是比代码的比赛，按名次发奖，不能直接领。详情见 " + drip.Link(p.Code))
	case p.Kind == "riddle":
		return errors.New("这是判定器红包，要在网页上按它的规则玩，不能直接领：" + drip.Link(p.Code))
	case p.Mine != nil:
		return fmt.Errorf("你已经领过这个红包了：%s %s", *p.Mine, dripPacketUnit(p))
	case p.IsSender && p.Currency != "drip":
		return fmt.Errorf("自己发的%s红包自己领不了", dripPacketUnit(p))
	case p.Over:
		return errors.New("红包已经结束，没有提交")
	case p.Left == 0:
		return errors.New("已经抢完了，没有提交")
	case p.Paused:
		return errors.New("发红包的人那边付不出来了，红包先暂停，没有提交")
	case p.OpenAt.After(now.Add(time.Minute)):
		return fmt.Errorf("还没到开抢时间（%s），没有提交", when(p.OpenAt.UnixMilli()))
	case p.Blocked:
		return errors.New("发红包的人把你拉黑了，没有提交")
	case p.TooLow:
		return fmt.Errorf("这个红包要 Lv%d 以上才能领，没有提交", p.MinLevel)
	case byToken && p.TokensOk != nil && !*p.TokensOk:
		return errors.New("发红包的人不让令牌领，请到网页上领：" + drip.Link(p.Code))
	case !byToken && len(p.Checks) > 0:
		return errors.New("这个红包在网页上要先过人机验证，请到网页上领：" + drip.Link(p.Code))
	case p.HasPassword && !withCode:
		return errors.New("这个红包要口令：加上 --code <口令>")
	case !p.HasPassword && withCode:
		return errors.New("这个红包不用口令：去掉 --code")
	}
	return nil
}

// dripUnit names what a packet is in. unit is the points site's own word; a
// currency hb does not know is shown as it is, never taken for 雨额.
func dripUnit(currency, unit string) string {
	switch {
	case currency == "drip":
		return "雨额"
	case currency == "ldc":
		return "LDC"
	case unit != "":
		return sanitizeText(unit, 20)
	case currency == "points":
		return "三方积分"
	}
	return sanitizeText(currency, 20)
}

func dripPacketUnit(p drip.Packet) string {
	if p.Points != nil {
		return dripUnit(p.Currency, p.Points.Unit)
	}
	return dripUnit(p.Currency, "")
}

func dripSplit(kind string) string {
	switch kind {
	case "equal":
		return "均分"
	case "code":
		return "比代码"
	case "riddle":
		return "判定器"
	}
	return "拼手气"
}

func dripPay(status string, p drip.Packet) string {
	where := "Credit"
	if p.Currency != "ldc" {
		where = "对方网站"
		if p.Points != nil {
			where = sanitizeText(p.Points.Name+"（"+p.Points.Host+"）", 100)
		}
	}
	switch status {
	case "done":
		if p.Currency != "ldc" {
			return "已付到你在 " + where + "的账号"
		}
		return "已付到你的 Credit，扣完手续费到账"
	case "failed":
		return "发红包的人暂时付不出来，这份给你留着，站点会自动补发"
	}
	return "在等 " + where + " 确认"
}

var dripKinds = map[string]string{
	"send": "发红包", "grab": "抢到", "refund": "退回", "mint": "测试发放", "adjust": "站长调整",
	"transfer_in": "收到转账", "transfer_out": "转账", "deposit": "转入", "withdraw": "转出", "dispute": "争议",
}

func dripKind(k string) string {
	if n, ok := dripKinds[k]; ok {
		return n
	}
	return sanitizeText(k, 20)
}

func writeDripCards(out io.Writer, items []drip.Card, empty string) error {
	if flagJSON {
		type item struct {
			drip.Card
			Link string `json:"link"`
		}
		all := make([]item, len(items))
		for i, c := range items {
			all[i] = item{c, drip.Link(c.Code)}
		}
		return writeJSON(out, map[string]any{"count": len(all), "items": all})
	}
	if len(items) == 0 {
		fmt.Fprintln(out, empty)
		return nil
	}
	u := ui.For(out)
	for _, c := range items {
		state := u.Good(fmt.Sprintf("剩 %d/%d 份", c.Left, c.Count))
		if c.Kind == "code" {
			state = u.Dim(fmt.Sprintf("前 %d 名分", c.Count))
		} else if c.Kind == "riddle" && c.Left > 0 {
			state = u.Good("奖池剩 " + c.Pool)
		} else if c.Kind == "riddle" {
			state = u.Dim("奖池分完了")
		} else if c.Left == 0 {
			state = u.Dim(fmt.Sprintf("抢完了（%d 份）", c.Count))
		} else if c.OpenAt.After(time.Now()) {
			state = u.Warn(when(c.OpenAt.UnixMilli())+" 开抢") + u.Dim(fmt.Sprintf(" · %d 份", c.Count))
		}
		fmt.Fprintf(out, "%s %s  %s\n    %s\n", u.Title(sanitizeText(c.Title, 60)),
			u.Dim("@"+sanitizeText(c.Sender, 60)+" · "+c.Total+" "+dripUnit(c.Currency, c.Unit)+" · "+dripSplit(c.Kind)), state, u.Link(drip.Link(c.Code)))
		if c.More > 0 {
			fmt.Fprintf(out, "    %s\n", u.Dim(fmt.Sprintf("ta 还有 %d 个能领的：hb drip square --by %s", c.More, sanitizeText(c.Sender, 60))))
		}
	}
	return nil
}

func writeDripPacket(out io.Writer, p drip.Packet, takers bool) {
	u := ui.For(out)
	fmt.Fprintf(out, "%s %s\n", u.Title(sanitizeText(p.Title, 60)), u.Dim("@"+sanitizeText(p.Sender.Username, 60)))
	shares := fmt.Sprintf("剩 %d/%d 份", p.Left, p.Count)
	if p.Kind == "code" {
		shares = fmt.Sprintf("前 %d 名分", p.Count)
	} else if p.Kind == "riddle" {
		shares = "到网页上玩"
	}
	fmt.Fprintf(out, "%s %s · %s · %s\n", p.Total, dripPacketUnit(p), dripSplit(p.Kind), shares)
	if p.Points != nil {
		fmt.Fprintln(out, u.Dim("三方积分："+sanitizeText(p.Points.Name+"（"+p.Points.Host+"）", 100)))
	}
	switch {
	case p.Over:
		fmt.Fprintln(out, u.Dim("已经结束"))
	case p.Paused:
		fmt.Fprintln(out, u.Warn("先暂停了：发红包的人那边付不出来"))
	case p.OpenAt.After(time.Now()):
		fmt.Fprintln(out, u.Warn(when(p.OpenAt.UnixMilli())+" 开抢"))
	default:
		fmt.Fprintln(out, u.Dim(when(p.ExpiresAt.UnixMilli())+" 过期"))
	}
	if p.MinLevel > 0 {
		fmt.Fprintf(out, "Lv%d 以上才能领\n", p.MinLevel)
	}
	if p.HasPassword {
		hint := ""
		if p.Hint != nil && *p.Hint != "" {
			hint = "，提示：" + sanitizeText(*p.Hint, 120)
		}
		fmt.Fprintln(out, "要口令"+hint)
	}
	if p.Mine != nil {
		fmt.Fprintf(out, "%s %s\n", u.Mark(true), u.Good("你领到了 "+*p.Mine+" "+dripPacketUnit(p)))
		if p.Pay != nil {
			fmt.Fprintln(out, dripPay(*p.Pay, p))
		}
	}
	fmt.Fprintln(out, u.Link(drip.Link(p.Code)))
	if takers {
		writeDripTitles(out, u, p)
	}
	if takers && len(p.Takers) > 0 {
		fmt.Fprintln(out, "\n"+u.Section(fmt.Sprintf("谁领到了（最近 %d 个）", len(p.Takers))))
		for _, t := range p.Takers {
			fmt.Fprintf(out, "  %s %s %s\n", u.Dim(when(t.At.UnixMilli())), u.Accent(sanitizeText(t.Username, 60)), t.Amount)
		}
	}
}

// writeDripTitles names who was lucky and who was fast. The sender is not in the running.
func writeDripTitles(out io.Writer, u *ui.UI, p drip.Packet) {
	after := func(k *drip.King) string {
		return "开抢后 " + (time.Duration(k.Ms) * time.Millisecond).String()
	}
	var lines []string
	add := func(title string, k *drip.King, about func(*drip.King) string) {
		if k != nil {
			lines = append(lines, "  "+title+" "+u.Accent(sanitizeText(k.Username, 60))+" "+u.Dim(about(k)))
		}
	}
	amount := func(k *drip.King) string { return k.Amount }
	add("手气王", p.Luckiest, amount)
	add("手速王", p.Fastest, after)
	add("手气亡", p.Unluckiest, amount)
	add("手速亡", p.Slowest, after)
	if len(p.Twins) == 2 {
		lines = append(lines, "  金额一样 "+u.Accent(sanitizeText(p.Twins[0], 60))+" 和 "+u.Accent(sanitizeText(p.Twins[1], 60)))
	}
	if len(lines) > 0 {
		fmt.Fprintln(out, "\n"+u.Section("称号")+"\n"+strings.Join(lines, "\n"))
	}
}
