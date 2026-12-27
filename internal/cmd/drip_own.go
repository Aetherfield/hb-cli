package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"hb/internal/auth"
	"hb/internal/ldc"
	"hb/internal/packet"
	"hb/internal/provider/drip"
	"hb/internal/provider/lafish"
	"hb/internal/ui"
)

// What one does on Drip with one's own packets and 雨额. The site opens these
// to the login cookie only.

const dripCookieHelp = "要用网页登录的 cookie，令牌不行。平时用令牌的话，另开一个档案：hb login drip --method clean --profile web，再加上 --profile web。"

// dripWait is before a lost line is opened again; tests shorten it.
var dripWait = 3 * time.Second

// askDrip is ask; tests answer it.
var askDrip = ask

// openDripPage is the site with a login that may do what its pages do.
func openDripPage() (*drip.Drip, auth.Session, error) {
	d, s, err := openDrip()
	if err == nil && s.Token != "" {
		err = errors.New("这件事" + dripCookieHelp)
	}
	return d, s, err
}

// dripRefs reads the packets named, each once.
func dripRefs(args []string) ([]string, error) {
	var codes []string
	for _, a := range args {
		code, err := drip.ParseRef(a)
		if err != nil {
			return nil, err
		}
		if !slices.Contains(codes, code) {
			codes = append(codes, code)
		}
	}
	return codes, nil
}

// dripRepeat repeats what the site does once however often it is asked, while it is
// not known whether it was done.
func dripRepeat(ctx context.Context, do func() error) error {
	for try := 0; ; try++ {
		err := do()
		if !dripInDoubt(err) || try == 2 || pause(ctx, dripAgain) != nil {
			return err
		}
	}
}

func newDripMineCmd(use, short string, got bool) *cobra.Command {
	var most int
	c := &cobra.Command{
		Use: use, Short: short, Args: cobra.NoArgs,
		Long: short + "，新的在前。" + dripCookieHelp,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if most < 1 || most > 1000 {
				return errors.New("--limit 要是 1 到 1000")
			}
			d, s, err := openDripPage()
			if err != nil {
				return err
			}
			var all drip.Mine
			for after := ""; ; {
				m, err := d.GetMine(cmd.Context(), s, got, after)
				if err != nil {
					return err
				}
				if after == "" {
					all.Sum = m.Sum
				}
				all.Items, all.More = append(all.Items, m.Items...), m.More
				if !m.More || len(m.Items) == 0 || len(all.Items) >= most {
					break
				}
				after = m.Items[len(m.Items)-1].Code
			}
			if len(all.Items) > most {
				all.Items, all.More = all.Items[:most], true
			}
			out := cmd.OutOrStdout()
			if flagJSON {
				return writeJSON(out, all)
			}
			writeDripMine(out, all, got)
			return nil
		},
	}
	c.Flags().IntVar(&most, "limit", 30, "最多列多少个（1–1000）")
	return c
}

func writeDripMine(out io.Writer, m drip.Mine, got bool) {
	u := ui.For(out)
	if len(m.Items) == 0 {
		fmt.Fprintln(out, "还没有")
		return
	}
	if m.Sum != nil {
		say := "一共发了 %d 个，被领走 %s 雨额、%s LDC"
		if got {
			say = "一共领了 %d 个，得到 %s 雨额、%s LDC"
		}
		fmt.Fprintln(out, u.Section(fmt.Sprintf(say, m.Sum.N, m.Sum.Drip, m.Sum.LDC)))
	}
	for _, p := range m.Items {
		unit := dripUnit(p.Currency, p.Unit)
		about, state := "", ""
		switch {
		case got && p.Amount != nil:
			about, state = "@"+sanitizeText(p.Sender, 60), u.Good("领到 "+*p.Amount+" "+unit)
		case p.Kind == "code":
			state = fmt.Sprintf("前 %d 名分", p.Count)
		case p.Kind == "riddle":
			state = "奖池剩 " + p.Pool
		default:
			state = fmt.Sprintf("剩 %d/%d 份", p.Left, p.Count)
		}
		if !got {
			about = p.Total + " " + unit + " · " + dripSplit(p.Kind)
			if p.Over {
				state += " · 结束了"
			}
		}
		fmt.Fprintf(out, "%s %s  %s  %s\n    %s\n", u.Dim(when(p.At.UnixMilli())), u.Title(sanitizeText(p.Title, 60)), u.Dim(about), state, u.Link(drip.Link(p.Code)))
	}
	if m.More {
		fmt.Fprintln(out, u.Dim("还有更早的，用 --limit 多列一些"))
	}
}

func newDripCloseCmd() *cobra.Command {
	var batch string
	var yes bool
	c := &cobra.Command{
		Use:   "close [红包链接|编号]...",
		Short: "提前结束自己发的红包",
		Long: "提前结束自己发的红包，可以一次写好几个，也可以用 --batch 结束整批。没领完的雨额退回，结束了就不能再打开。\n" +
			"先列出每个还剩多少，你确认了才动手。比赛和判定器有人参加以后结束不了。\n" + dripCookieHelp,
		Example: "  hb drip close chesz3q2\n  hb drip close --batch 261225-1a2b3c",
		RunE: func(cmd *cobra.Command, args []string) error {
			if (len(args) > 0) == (batch != "") {
				return errors.New("写上要结束的红包，或者用 --batch <批次号>，选一种")
			}
			codes, err := dripRefs(args)
			if err != nil {
				return err
			}
			if batch != "" {
				origin, err := dripOrigin()
				if err != nil {
					return err
				}
				b, err := loadBatchOf(origin, dripSendCmd, batch)
				if err != nil {
					return err
				}
				for _, r := range b.Rows {
					if r.State == sendOpen {
						codes = append(codes, r.ID)
					}
				}
				if len(codes) == 0 {
					return errors.New("这一批还没有发出去的红包")
				}
			}
			return closeDrips(cmd, codes, yes)
		},
	}
	c.Flags().StringVar(&batch, "batch", "", "结束这一批里发出去的全部红包，写批次号")
	c.Flags().BoolVarP(&yes, "yes", "y", false, "不再询问，直接结束（不是终端时必须给）")
	return c
}

func closeDrips(cmd *cobra.Command, codes []string, yes bool) error {
	d, s, err := openDripPage()
	if err != nil {
		return err
	}
	ctx, out := cmd.Context(), cmd.OutOrStdout()
	if _, err := d.GetMe(ctx, s); err != nil {
		return err
	}
	type result struct {
		Code    string `json:"code"`
		Title   string `json:"title"`
		State   string `json:"state"` // closed | over | failed | unknown
		Problem string `json:"problem,omitempty"`
	}
	all := make([]result, len(codes))
	open := 0
	u := ui.For(out)
	for i, code := range codes {
		p, err := d.GetPacket(ctx, s, code)
		if err != nil {
			return fmt.Errorf("%s：%w", code, err)
		}
		if !p.IsSender {
			return fmt.Errorf("「%s」（%s）不是这个号发的，什么都没有结束", sanitizeText(p.Title, 60), code)
		}
		all[i] = result{Code: code, Title: p.Title, State: "over"}
		left := "已经结束"
		if !p.Over {
			all[i].State, left = "", fmt.Sprintf("剩 %d/%d 份", p.Left, p.Count)
			open++
		}
		if !flagJSON {
			fmt.Fprintf(out, "%s %s  %s\n", u.Title(sanitizeText(p.Title, 60)), u.Dim(code+" · "+p.Total+" "+dripPacketUnit(p)), left)
		}
	}
	if open == 0 {
		if flagJSON {
			return writeJSON(out, all)
		}
		fmt.Fprintln(out, "都已经结束了，不用再动")
		return nil
	}
	if err := confirmAs(fmt.Sprintf("结束这 %d 个红包？结束后不能再打开", open), "结束", "没有结束", yes); err != nil {
		return err
	}
	var bad error
	for i := range all {
		r := &all[i]
		if r.State != "" {
			continue
		}
		err := dripRepeat(ctx, func() error { return d.Close(ctx, s, r.Code) })
		r.State = "closed"
		if err != nil {
			r.State, r.Problem = "failed", oneLine(strings.TrimPrefix(err.Error(), "drip: "))
			if dripInDoubt(err) {
				r.State = "unknown"
			}
			bad = errors.New("有红包没有结束，用 hb drip show 看现在的状态，可以再运行一次")
		}
		if !flagJSON {
			if err == nil {
				fmt.Fprintf(out, "%s 结束了 %s\n", u.Mark(true), sanitizeText(r.Title, 60))
			} else {
				fmt.Fprintf(out, "%s %s：%s\n", u.Mark(false), sanitizeText(r.Title, 60), r.Problem)
			}
		}
		if ctx.Err() != nil {
			for j := range all {
				if all[j].State == "" {
					all[j].State = "failed"
					all[j].Problem = "没有提交"
				}
			}
			break
		}
	}
	if flagJSON {
		if err := writeJSON(out, all); err != nil {
			return err
		}
	}
	return bad
}

func newDripAddCodeCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "add-code <红包链接|编号> <口令>...",
		Short: "给自己发的口令红包再加几个口令",
		Long: "给自己发的口令红包再加几个口令，原来的还能用。只有一开始就有口令、还没结束的红包能加，一个红包最多 32 个。\n" +
			"加了的口令去不掉。" + dripCookieHelp,
		Args: cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			code, err := drip.ParseRef(args[0])
			if err != nil {
				return err
			}
			if err := packet.DripPasswords(args[1:]); err != nil {
				return err
			}
			d, s, err := openDripPage()
			if err != nil {
				return err
			}
			n, err := d.AddPasswords(cmd.Context(), s, code, args[1:])
			if err != nil {
				return err
			}
			if flagJSON {
				return writeJSON(cmd.OutOrStdout(), map[string]any{"code": code, "count": n})
			}
			fmt.Fprintf(cmd.OutOrStdout(), "加好了，现在有 %d 个口令\n", n)
			return nil
		},
	}
}

func newDripPayoutCmd() *cobra.Command {
	var yes bool
	c := &cobra.Command{
		Use:   "payout <红包链接|编号>",
		Short: "补发自己的 LDC 或积分红包里没付出去的",
		Long: "自己发的 LDC 或三方积分红包付不出去时，先充值或换好密钥，再用这个让站点马上补发。不用也行，站点过一阵会自己补。\n" +
			"一次最多补 12 份，每份有自己的单号，不会付两次。" + dripCookieHelp,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			code, err := drip.ParseRef(args[0])
			if err != nil {
				return err
			}
			d, s, err := openDripPage()
			if err != nil {
				return err
			}
			p, err := d.GetPacket(cmd.Context(), s, code)
			if err != nil {
				return err
			}
			if !p.IsSender || p.Currency == "drip" {
				return errors.New("只能补发自己发的 LDC 或三方积分红包")
			}
			if err := confirmAs(fmt.Sprintf("给「%s」补发？会从你的账户付出去", sanitizeText(p.Title, 60)), "补发", "没有补发", yes); err != nil {
				return err
			}
			r, err := d.PayOut(cmd.Context(), s, code)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if flagJSON {
				return writeJSON(out, r)
			}
			fmt.Fprintf(out, "这次试了 %d 份，付成 %d 份，还有 %d 份没付\n", r.Tried, r.Done, r.Unpaid)
			if r.Paused != nil {
				fmt.Fprintln(out, ui.For(out).Warn("红包还暂停着："+sanitizeText(*r.Paused, 200)))
			}
			if r.Unpaid > 0 && r.Tried == 0 {
				fmt.Fprintln(out, "刚刚试过的要等 40 秒才能再试")
			}
			return nil
		},
	}
	c.Flags().BoolVarP(&yes, "yes", "y", false, "不再询问，直接补发（不是终端时必须给）")
	return c
}

func newDripChecksCmd() *cobra.Command {
	return &cobra.Command{
		Use: "checks", Short: "站点现在开着哪些人机验证", Args: cobra.NoArgs,
		Long: "发红包时「人机验证」现在能写哪些。不用登录。",
		RunE: func(cmd *cobra.Command, _ []string) error {
			d, err := dripSite()
			if err != nil {
				return err
			}
			on, err := d.Checks(cmd.Context())
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if flagJSON {
				return writeJSON(out, map[string]any{"on": append([]string{}, on...)})
			}
			if len(on) == 0 {
				fmt.Fprintln(out, "现在一个都没有开")
			}
			for _, c := range on {
				fmt.Fprintln(out, sanitizeText(c, 40))
			}
			return nil
		},
	}
}

func newDripPointsCmd() *cobra.Command {
	return &cobra.Command{
		Use: "points", Short: "能用来发红包的三方积分", Args: cobra.NoArgs,
		Long: "能用来发红包的三方积分，以及哪些已经存了你的密钥。密钥在网页发红包的地方填。" + dripCookieHelp,
		RunE: func(cmd *cobra.Command, _ []string) error {
			d, s, err := openDripPage()
			if err != nil {
				return err
			}
			all, err := d.Systems(cmd.Context(), s)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if flagJSON {
				return writeJSON(out, map[string]any{"count": len(all), "items": append([]drip.System{}, all...)})
			}
			if len(all) == 0 {
				fmt.Fprintln(out, "站点还没有接入三方积分")
			}
			u := ui.For(out)
			for _, x := range all {
				state := u.Dim("还没有存密钥")
				if x.Account != nil {
					state = u.Good("用 @" + sanitizeText(*x.Account, 60) + " 的密钥")
				}
				fmt.Fprintf(out, "%s %s  %s\n", u.Title(sanitizeText(x.Name, 60)), u.Dim(sanitizeText(x.Host, 100)+" · 最小 "+ldc.Amount(x.Step).String()+" "+sanitizeText(x.Unit, 20)), state)
			}
			return nil
		},
	}
}

func newDripLiveCmd() *cobra.Command {
	return &cobra.Command{
		Use: "live <红包链接|编号>", Short: "看着一个红包，有人领到就显示", Args: cobra.ExactArgs(1),
		Long: "看着一个红包，有人领到就显示一行，结束或者抢完就停，也可以按 Ctrl-C。不用登录，也不会替你领。\n加 --json 时一行一个 JSON。",
		RunE: func(cmd *cobra.Command, args []string) error {
			code, err := drip.ParseRef(args[0])
			if err != nil {
				return err
			}
			d, err := dripSite()
			if err != nil {
				return err
			}
			return watchDrip(cmd.Context(), cmd.OutOrStdout(), d, code)
		},
	}
}

func watchDrip(ctx context.Context, out io.Writer, d *drip.Drip, code string) error {
	u := ui.For(out)
	last, lost := -1, 0
	for {
		// the line first: what happens while the packet is read is heard on it
		l, err := d.OpenLive(ctx, code)
		if err == nil {
			var p drip.Packet
			if p, err = d.GetPacket(ctx, auth.Session{}, code); err == nil {
				if last < 0 && !flagJSON {
					writeDripPacket(out, p, false)
				}
				if last != p.Left && flagJSON {
					_ = json.NewEncoder(out).Encode(drip.Event{Left: &p.Left, Over: p.Over, Paused: p.Paused})
				} else if last >= 0 && last != p.Left {
					fmt.Fprintln(out, u.Dim(fmt.Sprintf("断线的时候有人领了，现在剩 %d 份", p.Left)))
				}
				last = p.Left
				if p.Over || p.Left == 0 {
					l.Close()
					return nil
				}
				for err == nil {
					var e drip.Event
					if e, err = l.Next(ctx); err != nil {
						break
					}
					lost = 0
					if flagJSON {
						_ = json.NewEncoder(out).Encode(e)
					} else if e.Taker != nil {
						line := fmt.Sprintf("%s %s %s %s", u.Dim(when(e.Taker.At.UnixMilli())), u.Accent(sanitizeText(e.Taker.Username, 60)), sanitizeText(e.Taker.Amount, 40), dripPacketUnit(p))
						if e.Left != nil {
							line += u.Dim(fmt.Sprintf("  剩 %d 份", *e.Left))
						}
						fmt.Fprintln(out, line)
					}
					if e.Paused && !flagJSON {
						fmt.Fprintln(out, u.Warn("先暂停了：发红包的人那边付不出来"))
					}
					if e.Left != nil {
						last = *e.Left
					}
					if e.Over || e.Left != nil && *e.Left == 0 {
						l.Close()
						if !flagJSON {
							fmt.Fprintln(out, map[bool]string{true: "结束了", false: "抢完了"}[e.Over])
						}
						return nil
					}
				}
			}
			l.Close()
		}
		if ctx.Err() != nil {
			return nil // Ctrl-C
		}
		var ae *drip.APIError
		if errors.As(err, &ae) && ae.Status < 500 {
			return err
		}
		if lost++; lost > 5 {
			return fmt.Errorf("连不上了：%w", err)
		}
		if pause(ctx, dripWait) != nil {
			return nil
		}
	}
}

var transferIDRe = regexp.MustCompile(`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)

func newDripTransferCmd() *cobra.Command {
	var remark, id string
	c := &cobra.Command{
		Use:   "transfer <卡号|@用户名> <数量>",
		Short: "转雨额给别人",
		Long: "转雨额给别人。先找出对方是谁，你在终端里确认了才转；转出去就收不回来，也没有跳过确认的选项。\n" +
			"每一笔有自己的单号，站点对同一个单号只转一次。没收到答复时，用 --id 加上那个单号再运行一次，不会多转。\n" + dripCookieHelp,
		Example: "  hb drip transfer @neo 5 --remark 奶茶\n  hb drip transfer \"0254 1234 5678\" 5",
		Args:    cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			amount, err := ldc.ParseAmount(strings.TrimSpace(args[1]))
			if err != nil {
				return errors.New("数量要大于 0，最多两位小数")
			}
			remark = strings.Join(strings.Fields(remark), " ")
			if utf8.RuneCountInString(remark) > 60 {
				return errors.New("附言最多 60 个字")
			}
			if id != "" && !transferIDRe.MatchString(id) {
				return errors.New("--id 要是上一次给出的单号")
			}
			if _, ok := drip.CardNumber(args[0]); !ok && utf8.RuneCountInString(strings.TrimPrefix(strings.TrimSpace(args[0]), "@")) < 2 {
				return errors.New("要写卡号（0254 开头的 12 位数字）或者完整的用户名")
			}
			return transferDrip(cmd, args[0], amount, remark, id)
		},
	}
	c.Flags().StringVar(&remark, "remark", "", "附言，最多 60 个字")
	c.Flags().StringVar(&id, "id", "", "上次没收到答复的那笔的单号，再问一次用")
	return c
}

func transferDrip(cmd *cobra.Command, who string, amount ldc.Amount, remark, id string) error {
	d, s, err := openDripPage()
	if err != nil {
		return err
	}
	ctx, out, errOut := cmd.Context(), cmd.OutOrStdout(), cmd.ErrOrStderr()
	me, err := d.GetMe(ctx, s)
	if err != nil {
		return err
	}
	to, err := d.FindPerson(ctx, s, who)
	var ae *drip.APIError
	if errors.As(err, &ae) && ae.Code == "missing" {
		return errors.New("找不到这个人：用户名要写完整，对方还要登录过 Drip；你拉黑的人也找不到")
	}
	if err != nil {
		return err
	}
	if to.ID <= 0 || to.Username == "" {
		return errors.New("drip: 看不懂站点说的收款人，没有转")
	}
	if to.ID == me.User.ID {
		return errors.New("不能转给自己")
	}
	again := id != ""
	if !again {
		id = lafish.NewRequestID()
	}
	u := ui.For(errOut)
	fmt.Fprintf(errOut, "从 %s（有 %s 雨额）转给 %s %s\n", u.Accent("@"+oneLine(me.User.Username)), me.Balance, u.Accent("@"+oneLine(to.Username)), u.Dim("数字 ID "+strconv.FormatInt(to.ID, 10)))
	if remark != "" {
		fmt.Fprintln(errOut, "附言："+oneLine(remark))
	}
	if again {
		fmt.Fprintln(errOut, "用上次的单号："+id)
	}
	if err := askDrip(fmt.Sprintf("转 %s 雨额给 @%s？转出去收不回来", amount, oneLine(to.Username)), "转"); err != nil {
		return err
	}
	fmt.Fprintln(errOut, u.Dim("单号 "+id))
	var balance string
	err = dripRepeat(ctx, func() (err error) {
		balance, err = d.Transfer(ctx, s, to.ID, amount.String(), remark, id)
		return err
	})
	if dripInDoubt(err) {
		return fmt.Errorf("不知道转了没有（%w）。别重新转，加上 --id %s 再运行一次，转过就不会再转", err, id)
	}
	if errors.As(err, &ae) && ae.Code == "conflict" {
		return errors.New("这个单号转过别的数量或别的人，没有再转")
	}
	if err != nil {
		return err
	}
	if flagJSON {
		return writeJSON(out, map[string]any{"id": id, "to": to, "amount": amount.String(), "balance": balance})
	}
	fmt.Fprintf(out, "%s 转了 %s 雨额给 @%s，还有 %s\n", ui.For(out).Mark(true), amount, oneLine(to.Username), balance)
	return nil
}
