package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"hb/internal/auth"
	"hb/internal/httpx"
	"hb/internal/ldc"
	"hb/internal/provider/lafish"
	"hb/internal/ui"
)

// hb balance and hb withdraw: the account's 🐟额 on lafish, and moving it to
// the account's own LINUX DO Credit.

// How long hb withdraw watches for the result; tests shorten it.
var (
	withdrawWatch = 20 * time.Second
	withdrawPoll  = 2 * time.Second
)

func fish(minor int64) string { return ldc.Amount(minor).String() + " 🐟" }

func newBalanceCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "balance",
		Short: "我在 lafish 的🐟额",
		Long:  "看 lafish 上的🐟额：可用多少、正在转出多少、还在红包里多少，和最近的转出。只读，个人令牌也能用。\n这不是 LINUX DO Credit 的余额，那个要到 credit.linux.do 上看。",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ls, err := claimSession(cmd.Context())
			if err != nil {
				return err
			}
			b, err := ls.lf.Balance(cmd.Context(), ls.s)
			if err != nil {
				return balanceError(err)
			}
			out := cmd.OutOrStdout()
			recent := []lafish.Withdrawal{}
			for _, it := range b.Items {
				if it.Withdrawal != nil {
					recent = append(recent, *it.Withdrawal)
				}
			}
			if flagJSON {
				return printJSON(out, map[string]any{
					"origin": lafish.Origin(), "available": ldc.Amount(b.Account.AvailableMinor).String(),
					"withdrawing": ldc.Amount(b.Account.WithdrawingMinor).String(), "in_packets": ldc.Amount(b.Account.UnclaimedMinor).String(),
					"withdrawals": recent,
				})
			}
			u := ui.For(out)
			fmt.Fprintf(out, "可用 %s\n", u.Good(fish(b.Account.AvailableMinor)))
			if n := b.Account.WithdrawingMinor; n > 0 {
				fmt.Fprintf(out, "转出中 %s\n", fish(n))
			}
			if n := b.Account.UnclaimedMinor; n > 0 {
				fmt.Fprintf(out, "在红包里还没领走 %s\n", fish(n))
			}
			if len(recent) > 0 {
				fmt.Fprintln(out, "\n"+u.Section("最近的转出"))
			}
			for _, w := range recent[:min(len(recent), 5)] {
				fmt.Fprintf(out, "%s  %s  %s\n", u.Dim(time.UnixMilli(w.CreatedAt).Local().Format("01-02 15:04")), fish(w.DebitMinor), withdrawalText(w))
			}
			return nil
		},
	}
}

func balanceError(err error) error {
	var ae *lafish.APIError
	if errors.As(err, &ae) && ae.Code == "BALANCE_NOT_OPEN" {
		return errors.New("这个账号在 lafish 还没有🐟额（领过🐟额红包、收到过🐟，或者开通 PLUS 才有）")
	}
	return err
}

func withdrawalText(w lafish.Withdrawal) string {
	switch w.Status {
	case "sent":
		return "已发放"
	case "failed":
		why := map[string]string{
			"recipient":     "Credit 上没有这个账户，先去 credit.linux.do 登录一次再转",
			"self_payment":  "Credit 不能发给自己",
			"configuration": "平台的支付配置有问题",
			"validation":    "Credit 没收这笔",
		}[w.Failure]
		if why == "" {
			why = "原因看网页"
		}
		return "没有发出去，🐟 已退回：" + why
	}
	switch w.Wait {
	case "quota":
		if w.ResumeAt > 0 {
			return "发放中，平台今天的额度用完了，" + time.UnixMilli(w.ResumeAt).Local().Format("01-02 15:04") + " 后继续"
		}
		return "发放中，平台今天的额度用完了，明天继续"
	case "funds", "credentials":
		return "发放中，等平台账户"
	case "checking":
		return "发放中，正在向 Credit 核对结果"
	case "attention":
		return "发放中，要站长看一下"
	}
	return "发放中，在排队"
}

func newWithdrawCmd() *cobra.Command {
	var all, yes bool
	cmd := &cobra.Command{
		Use:   "withdraw <数量>",
		Short: "把自己在 lafish 的🐟额转到自己的 LDC 钱包",
		Long: "把你在 lafish 上的🐟额转到你自己的 LINUX DO Credit 账户，和网页上的「转出」是同一件事，不用添加商户。\n" +
			"只能转给自己。Credit 会从到账里扣分发费，费率看 lafish 在 Credit 的等级，会变，hb 查不到；实际费率写在 Credit 那条记录的备注里。\n" +
			"平台当天额度用完时，顺延到第二天。\n" +
			"要先登录过一次 credit.linux.do，不然收不到（🐟会退回）。\n\n" +
			"lafish 不让个人令牌转出，要用 cookie 登录。平时用令牌的话，另开一个档案就行，不影响 hb watch：\n" +
			"  hb login lafish --method ext --profile web\n" +
			"  hb withdraw 10 --profile web",
		Example: "  hb withdraw 10\n  hb withdraw --all",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if all == (len(args) == 1) {
				return errors.New("写上数量，或者用 --all 全部转出，二选一")
			}
			var amount ldc.Amount
			if !all {
				var err error
				if amount, err = ldc.ParseAmount(args[0]); err != nil {
					return err
				}
			}
			if !yes && (flagJSON || !interactive()) {
				return errors.New("要你确认：在终端里运行，或者加 --yes")
			}
			ls, err := claimSession(cmd.Context())
			if err != nil {
				return err
			}
			if ls.s.Token != "" {
				return errors.New("lafish 不让个人令牌转出，要用 cookie 登录。另开一个档案就行，令牌登录照旧：\n" +
					"  hb login lafish --method ext --profile web\n  hb withdraw … --profile web")
			}
			return withdraw(cmd.Context(), ls.lf, ls.s, amount, yes, cmd.OutOrStdout())
		},
	}
	cmd.Flags().BoolVar(&all, "all", false, "可用的全部转出")
	cmd.Flags().BoolVar(&yes, "yes", false, "不再询问，直接转")
	return cmd
}

// withdraw moves amount, or everything when it is 0.
func withdraw(ctx context.Context, lf *lafish.Lafish, s auth.Session, amount ldc.Amount, yes bool, out io.Writer) error {
	me, err := lf.GetViewer(ctx, s)
	if err != nil {
		return err
	}
	b, err := lf.Balance(ctx, s)
	if err != nil {
		return balanceError(err)
	}
	available, least, most := ldc.Amount(b.Account.AvailableMinor), ldc.Amount(b.Settings.WithdrawMinMinor), ldc.Amount(b.Settings.WithdrawMaxMinor)
	if amount == 0 {
		amount = available
	}
	switch {
	case !b.Settings.WithdrawEnabled:
		return errors.New("lafish 现在暂停了转出")
	case available <= 0:
		return fmt.Errorf("没有可用的🐟（可用 %s）", available)
	case amount > available:
		return fmt.Errorf("可用只有 %s 🐟", available)
	case amount < least && amount != available:
		return fmt.Errorf("一笔至少 %s 🐟；不到这个数的，只能用 --all 一次转完", least)
	case amount > most:
		return fmt.Errorf("一笔最多 %s 🐟，分几笔转", most)
	}
	u := ui.For(out)
	if !yes {
		fmt.Fprintf(out, "\n把你在 lafish 上的 %s 转到你自己的 LINUX DO Credit 账户（%s）\n你现在可用 %s，转完剩 %s\n%s\n\n",
			u.Accent(fish(int64(amount))), u.Accent("@"+sanitizeText(me.Username, 40)), fish(int64(available)), fish(int64(available-amount)),
			u.Dim("Credit 会从到账里扣分发费，费率看 lafish 在 Credit 的等级。提交后不能取消；没发成的话，🐟会退给你"))
		if err := ask("转到自己的 Credit 账户吗？", "转"); err != nil {
			return err
		}
	}
	w, err := sendWithdrawal(ctx, lf, s, b.Settings.Version, amount.String())
	if err != nil {
		return err
	}
	for deadline := time.Now().Add(withdrawWatch); w.Status == "sending" && time.Now().Before(deadline); {
		select {
		case <-ctx.Done():
			deadline = time.Time{}
			continue
		case <-time.After(withdrawPoll):
		}
		next, err := lf.Withdrawal(ctx, s, w.ID)
		if err != nil {
			break // it is made: only its news is missing
		}
		w = next
	}
	if flagJSON {
		if err := printJSON(out, w); err != nil {
			return err
		}
	}
	if w.Status == "failed" {
		return errors.New(withdrawalText(w))
	}
	if !flagJSON {
		fmt.Fprintf(out, "%s 转 %s 到自己的 Credit 账户（@%s）：%s\n", u.Mark(true), fish(w.DebitMinor), sanitizeText(w.RecipientUsername, 40), withdrawalText(w))
		if w.Status == "sending" {
			fmt.Fprintln(out, u.Dim("  已经提交好了，别再转一次；hb balance 看结果"))
		}
	}
	return nil
}

// sendWithdrawal sends one 转出. Where the answer was lost, it is sent once
// more as the same request, which the site does only once.
func sendWithdrawal(ctx context.Context, lf *lafish.Lafish, s auth.Session, version int, amount string) (lafish.Withdrawal, error) {
	id := lafish.NewRequestID()
	w, err := lf.Withdraw(ctx, s, id, version, amount)
	if inDoubt(err) && ctx.Err() == nil {
		w, err = lf.Withdraw(ctx, s, id, version, amount)
	}
	if inDoubt(err) {
		return w, fmt.Errorf("不知道转出成了没有（%w）。先用 hb balance 看有没有这一笔，别直接再转", err)
	}
	return w, err
}

// inDoubt: the site may have done it all the same.
func inDoubt(err error) bool {
	if err == nil {
		return false
	}
	var limited *httpx.RateLimitedError
	if errors.As(err, &limited) {
		return false
	}
	var ae *lafish.APIError
	if errors.As(err, &ae) {
		return ae.Status >= http.StatusInternalServerError && !strings.HasPrefix(ae.Code, "BALANCE_")
	}
	return true
}
