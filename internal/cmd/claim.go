package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/huh"
	"github.com/spf13/cobra"

	"hb/internal/capbridge"
	"hb/internal/ecoji"
	"hb/internal/httpx"
	"hb/internal/provider/drip"
	"hb/internal/provider/lafish"
	"hb/internal/zyese"
)

func newClaimCmd() *cobra.Command {
	var code string
	var yes bool
	cmd := &cobra.Command{
		Use:   "claim <红包链接|id>",
		Short: "领一个 lafish 红包：点一下就领的直接领，口令红包用 --code 提交一次",
		Long: `领一个 lafish 红包。先显示红包的信息，你确认后提交一次：

  点一下就领的红包   hb claim <红包>
  口令红包          hb claim <红包> --code <口令>（在这个红包的页上兑换）

不知道口令属于哪个红包，用 hb redeem <口令> 在全站查找。
代码判定红包用 hb play <红包> --input …，矿洞夺宝用 hb kddb。

要 Cap 人机验证时，hb 在本机打开一个临时验证页，由你在自己的浏览器里完成，
通过后继续同一次提交。要 Turnstile 的红包请到红包页上领。
不猜口令，不循环，失败不自动重试。`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runClaim(cmd, args[0], code, yes)
		},
	}
	f := cmd.Flags()
	f.StringVar(&code, "code", "", "这个红包的口令（口令红包）")
	f.BoolVarP(&yes, "yes", "y", false, "不再询问，直接提交（不是终端时必须给）")
	return cmd
}

func newRedeemCmd() *cobra.Command {
	var yes bool
	var pick int
	cmd := &cobra.Command{
		Use:   "redeem <口令>",
		Short: "首页口令兑换：先查口令匹配到哪些红包，你选定、确认后领一个",
		Long: `首页口令兑换。先在全站查这个口令匹配到哪些红包（只查，不领），
列出来给你看；你选定一个、确认后，在那个红包上提交一次。

查找本身算一次尝试，账号有冷却（站长定，默认几秒）；冷却中 hb 会说要等多久，不会自动重试。
发红包的人关了首页兑换的红包查不到，这时用 hb claim <红包> --code <口令>。

口令由你提供：6–32 个汉字、英文字母或数字，不合格的不会发出去。`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runRedeem(cmd, args[0], pick, yes)
		},
	}
	f := cmd.Flags()
	f.IntVar(&pick, "pick", 0, "匹配到多个红包时，领第几个（从 1 数）")
	f.BoolVarP(&yes, "yes", "y", false, "不再询问，直接提交（不是终端时必须给）")
	return cmd
}

// claimSession opens the saved lafish session; tests swap it for a fake site.
var claimSession = openLafish

func runClaim(cmd *cobra.Command, ref, code string, yes bool) error {
	if id, ok := drip.ParseLink(ref); ok { // a Drip link says itself where it belongs
		return runDripClaim(cmd, id, code, yes)
	}
	id, err := resolvePacketRef(ref)
	if err != nil {
		return err
	}
	password := ""
	if cmd.Flags().Changed("code") {
		if password, err = lafish.NormalizePassword(code); err != nil {
			return err
		}
	}
	ctx := cmd.Context()
	ls, err := claimSession(ctx)
	if err != nil {
		return err
	}
	act, err := ls.lf.GetActivity(ctx, ls.s, id)
	if err != nil {
		return fmt.Errorf("read packet %s: %w", id, err)
	}
	out, errOut := cmd.OutOrStdout(), cmd.ErrOrStderr()
	showPacket(out, act)
	if err := claimable(act, password != ""); err != nil {
		return err
	}
	// A one-click claim through hb is only made with a personal token, as hb
	// watch and the MCP server do: the recipient list then marks it, and the
	// sender can turn it off. With the cookie it would look like a click.
	if password == "" && ls.s.Token == "" {
		return fmt.Errorf("直接领取只在用个人令牌登录 lafish 时可用（名单上会标出令牌领取，发红包的人也能关掉）：请运行 `hb login lafish --method token`，或在网页上领 %s", packetLink(id))
	}
	if err := confirm(fmt.Sprintf("领取「%s」？", oneLine(act.Title)), yes); err != nil {
		return err
	}
	check := capCheck(act.Title, errOut)
	var raw json.RawMessage
	if password == "" {
		raw, err = ls.lf.ClaimDirectWithHumanCheck(ctx, ls.s, id, check)
	} else {
		raw, err = ls.lf.ClaimPasswordWithHumanCheck(ctx, ls.s, id, password, "", "", check)
	}
	if err != nil {
		return claimError(err, id)
	}
	return showClaimResult(out, raw)
}

func runRedeem(cmd *cobra.Command, input string, pick int, yes bool) error {
	password, err := lafish.NormalizePassword(input)
	if err != nil {
		return err
	}
	ctx := cmd.Context()
	ls, err := claimSession(ctx)
	if err != nil {
		return err
	}
	r, err := ls.lf.DiscoverRedemption(ctx, ls.s, password)
	if err != nil {
		return claimError(err, "")
	}
	out, errOut := cmd.OutOrStdout(), cmd.ErrOrStderr()
	if len(r.Items) == 0 {
		return errors.New("没有匹配到红包：口令可能不对，也可能发红包的人关了首页兑换。知道是哪个红包的话，用 hb claim <红包> --code <口令> 在它的页上兑换")
	}
	fmt.Fprintf(out, "这个口令匹配到 %d 个红包：\n", len(r.Items))
	for i, it := range r.Items {
		fmt.Fprintf(out, "  %d. %s\n", i+1, describeItem(it))
	}
	if r.Total != nil && *r.Total > len(r.Items) {
		fmt.Fprintf(out, "  （共 %d 个，这里只列出前 %d 个；其余的请在网页上看）\n", *r.Total, len(r.Items))
	}

	chosen := -1
	switch {
	case pick != 0:
		if pick < 1 || pick > len(r.Items) {
			return fmt.Errorf("--pick %d 不在 1–%d 之内", pick, len(r.Items))
		}
		chosen = pick - 1
	case len(r.Items) == 1:
		chosen = 0
	case r.SelectedActivityID != "":
		for i, it := range r.Items {
			if it.ID == r.SelectedActivityID {
				chosen = i
			}
		}
	}
	asked := false
	if chosen < 0 {
		if !interactive() {
			return errors.New("匹配到多个红包：用 --pick <序号> 选一个")
		}
		opts := make([]choice, 0, len(r.Items)+1)
		for i, it := range r.Items {
			opts = append(opts, choice{Label: fmt.Sprintf("%d. %s", i+1, describeItem(it)), Value: strconv.Itoa(i)})
		}
		opts = append(opts, choice{Label: "都不领", Value: "-1"})
		v, err := selectOne("领哪一个？", opts)
		if err != nil {
			return err
		}
		if chosen, _ = strconv.Atoi(v); chosen < 0 {
			fmt.Fprintln(out, "没有领取。")
			return nil
		}
		asked = true
	}
	it := r.Items[chosen]
	if it.Claimed() {
		fmt.Fprintf(out, "「%s」你已经领过了，没有再提交。\n", oneLine(it.Title))
		return nil
	}
	if it.Status != "" && it.Status != "active" {
		return fmt.Errorf("「%s」现在不是进行中（%s），没有提交", oneLine(it.Title), it.Status)
	}
	if !asked {
		if err := confirm(fmt.Sprintf("用这个口令领取「%s」？", oneLine(it.Title)), yes); err != nil {
			return err
		}
	}
	if r.ID == "" || r.ClaimSubmissionID == "" {
		return errors.New("lafish 的查找结果里没有可以接着领取的编号，没有提交；请在网页上领")
	}
	// The claim continues the lookup's attempt, as the site's own page does:
	// same claim submission, and the lookup's id.
	raw, err := ls.lf.ClaimPasswordWithHumanCheck(ctx, ls.s, it.ID, password, r.ClaimSubmissionID, r.ID, capCheck(it.Title, errOut))
	if err != nil {
		return claimError(err, it.ID)
	}
	return showClaimResult(out, raw)
}

// claimable refuses, before anything is sent, what `hb claim` is not for.
func claimable(a lafish.Activity, withCode bool) error {
	if a.Status != "active" {
		return fmt.Errorf("红包现在不是进行中（%s），没有提交", a.Status)
	}
	switch a.ParticipationMode {
	case "code":
		return errors.New("这是代码判定红包：用 hb play <红包> --input <内容> 提交")
	case "password":
		if !withCode {
			return errors.New("这个红包要口令：hb claim <红包> --code <口令>")
		}
	case "direct":
		if withCode {
			return errors.New("这个红包点一下就领，不用口令：去掉 --code")
		}
	}
	if a.HumanCheck && a.HumanCheckMethod != "" && a.HumanCheckMethod != "cap" {
		return fmt.Errorf("这个红包要 %s 人机验证，hb 不替你过：请在浏览器里领 %s", a.HumanCheckMethod, packetLink(a.ID))
	}
	return nil
}

func showPacket(out io.Writer, a lafish.Activity) {
	fmt.Fprintf(out, "%s  [%s]\n", oneLine(a.Title), a.Status)
	fmt.Fprintf(out, "领取方式：%s\n", claimModeName(a.ParticipationMode))
	if a.DeadlineAt != "" {
		fmt.Fprintf(out, "截止：%s\n", a.DeadlineAt)
	}
	if a.HumanCheck {
		m := a.HumanCheckMethod
		if m == "" {
			m = "人机验证"
		}
		fmt.Fprintf(out, "领取前要人机验证（%s）\n", m)
	}
	fmt.Fprintf(out, "红包页：%s\n", packetLink(a.ID))
}

func claimModeName(m string) string {
	switch m {
	case "direct":
		return "点一下就领"
	case "password":
		return "口令"
	case "code":
		return "代码判定"
	case "":
		return "未知"
	}
	return m
}

func describeItem(it lafish.RedemptionItem) string {
	s := fmt.Sprintf("「%s」[%s]", oneLine(it.Title), it.Status)
	if it.DeadlineAt != "" {
		s += " 截止 " + it.DeadlineAt
	}
	if it.HumanCheck {
		s += " · 要人机验证"
	}
	if it.Claimed() {
		s += " · 已领过"
	}
	return s
}

// confirm asks y/n on a terminal; elsewhere only --yes goes ahead.
func confirm(question string, yes bool) error {
	return confirmAs(question, "领取", "没有领取", yes)
}

// confirmAs is confirm with the words for yes and for having said no.
func confirmAs(question, affirm, declined string, yes bool) error {
	if yes {
		return nil
	}
	if !interactive() {
		return errors.New("不是交互终端：确认要提交的话加 --yes")
	}
	ok := false
	if err := huh.NewConfirm().Title(question).Affirmative(affirm).Negative("算了").Value(&ok).Run(); err != nil {
		return err
	}
	if !ok {
		return errors.New(declined)
	}
	return nil
}

// capCheck opens the temporary Cap page on loopback in the person's own
// browser; they start the check themselves. Messages go to w.
func capCheck(title string, w io.Writer) lafish.HumanCheckFunc {
	return func(ctx context.Context, c lafish.HumanCheckChallenge) (string, error) {
		site, err := lafish.CurrentSite()
		if err != nil {
			return "", err
		}
		return capbridge.Solve(ctx, capbridge.Options{
			Origin:   site.CapOrigin,
			Endpoint: c.Endpoint,
			Title:    title,
			Open:     zyese.OpenBrowser,
			Say:      func(m string) { fmt.Fprintln(w, m) },
		})
	}
}

// claimError says why one submission did not go through, and where the
// packet is. Nothing is retried.
func claimError(err error, id string) error {
	where := ""
	if id != "" {
		where = "（红包页：" + packetLink(id) + "）"
	}
	var rl *httpx.RateLimitedError
	var ae *lafish.APIError
	switch {
	case errors.As(err, &rl):
		wait := "冷却结束（站点没说要多久）"
		if rl.RetryAfter > 0 {
			wait = rl.RetryAfter.Round(time.Second).String()
		}
		if rl.RetryAfter > 0 {
			wait += " 后"
		}
		return fmt.Errorf("还在冷却，或请求太频繁：%s再自己试（hb 不会自动重试）", wait)
	case lafish.HumanCheckMethod(err) == "cap":
		return fmt.Errorf("Cap 验证没有被接受，没有领取；请在浏览器里领%s", where)
	case lafish.HumanCheckMethod(err) != "":
		return fmt.Errorf("这个红包要 Turnstile 人机验证，hb 不替你过：请在浏览器里领%s", where)
	case errors.Is(err, capbridge.ErrCanceled), errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return fmt.Errorf("Cap 验证没有完成，没有领取%s", where)
	case errors.As(err, &ae):
		return fmt.Errorf("%w%s", err, where)
	}
	return err
}

// showClaimResult prints a ClaimResult (contracts ClaimResult) in words.
func showClaimResult(out io.Writer, raw json.RawMessage) error {
	if flagJSON {
		_, err := fmt.Fprintln(out, string(raw))
		return err
	}
	var r struct {
		Result string `json:"result"`
		Claim  *struct {
			Amount string `json:"amount"`
		} `json:"claim"`
		Registration *struct {
			DrawAt string `json:"drawAt"`
		} `json:"registration"`
		Message string `json:"message"`
	}
	if json.Unmarshal(raw, &r) != nil || r.Result == "" {
		fmt.Fprintf(out, "提交结果：%s\n", string(raw))
		return nil
	}
	amount := ""
	if r.Claim != nil && r.Claim.Amount != "" {
		amount = "：" + r.Claim.Amount
	}
	switch r.Result {
	case "claimed":
		fmt.Fprintf(out, "领到了%s\n", amount)
	case "already_claimed":
		fmt.Fprintf(out, "你之前已经领过这个红包了%s\n", amount)
	case "registered", "already_registered":
		s := "报名成功"
		if r.Result == "already_registered" {
			s = "已经报过名了"
		}
		if r.Registration != nil && r.Registration.DrawAt != "" {
			s += "，开奖时间 " + r.Registration.DrawAt
		}
		fmt.Fprintln(out, s)
	case "incorrect":
		fmt.Fprintln(out, "口令不对，没有领到。")
	case "ended", "archived":
		fmt.Fprintln(out, "红包已经结束，没有领到。")
	case "draft":
		fmt.Fprintln(out, "红包还没开放，没有领到。")
	case "cancelled":
		fmt.Fprintln(out, "这次领取已取消。")
	case "rejected", "judged":
		fmt.Fprintf(out, "结果：%s %s\n", r.Result, oneLine(r.Message))
	default:
		fmt.Fprintf(out, "提交结果：%s\n", string(raw))
	}
	return nil
}

func packetLink(id string) string {
	if code, err := ecoji.Encode(id); err == nil {
		return lafish.Origin() + "/🧧/" + code
	}
	return lafish.Origin()
}

// oneLine keeps a sender-written title from moving the terminal around.
func oneLine(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0) {
			return ' '
		}
		return r
	}, s)
	if r := []rune(s); len(r) > 80 {
		s = string(r[:80]) + "…"
	}
	return strings.TrimSpace(s)
}
