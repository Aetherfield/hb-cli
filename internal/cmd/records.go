package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"hb/internal/auth"
	"hb/internal/provider/lafish"
	"hb/internal/ui"
)

// recordsClient is the part of lafish.Lafish that hb sent and hb received use.
type recordsClient interface {
	History(ctx context.Context, s auth.Session) (lafish.HistorySummary, error)
	Sent(ctx context.Context, s auth.Session, o lafish.RecordOptions) (lafish.SentList, error)
	Joined(ctx context.Context, s auth.Session, o lafish.RecordOptions) (lafish.ParticipationList, error)
}

type recordsOptions struct {
	Status string
	Limit  int
	JSON   bool
}

func newSentCmd() *cobra.Command {
	return recordsCmd("sent", "我在 lafish 发出的红包",
		`列出你在 lafish 发出的红包，新的在前，草稿也算。只读，不能在这里改或结束红包。`,
		[]string{"all", "draft", "active", "ended"}, executeSent)
}

func newReceivedCmd() *cobra.Command {
	return recordsCmd("received", "我在 lafish 领到和报名的红包",
		`列出你在 lafish 领过和报过名的红包，新的在前，带金额和发放状态。

领到不等于到账：商户直发的红包要看后面的发放状态。发放暂停、发放失败的要到网页上处理。`,
		[]string{"all", "active", "ended"}, executeReceived)
}

func recordsCmd(use, short, long string, statuses []string, run func(context.Context, recordsClient, auth.Session, recordsOptions, io.Writer) error) *cobra.Command {
	var opts recordsOptions
	cmd := &cobra.Command{
		Use:   use,
		Short: short,
		Long:  long,
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			opts.JSON = flagJSON
			if !slices.Contains(statuses, opts.Status) {
				return fmt.Errorf("--status 只能是 %s", strings.Join(statuses, "、"))
			}
			if opts.Limit < 1 {
				return errors.New("--limit 至少是 1")
			}
			ls, err := claimSession(cmd.Context())
			if err != nil {
				return err
			}
			return run(cmd.Context(), ls.lf, ls.s, opts, cmd.OutOrStdout())
		},
	}
	cmd.Flags().StringVar(&opts.Status, "status", "all", "红包的状态："+strings.Join(statuses, " | "))
	cmd.Flags().IntVar(&opts.Limit, "limit", 20, "最多看几个")
	return cmd
}

// siteStatus is the site's name for a status: its "ended" leaves out the
// archived ones.
func siteStatus(s string) string {
	if s == "ended" {
		return "finished"
	}
	return s
}

// pages reads pages until limit items or the end.
func pages[T any](limit int, read func(cursor string) (items []T, next string, total int, err error)) (all []T, total int, err error) {
	cursor := ""
	for {
		items, next, n, err := read(cursor)
		if err != nil {
			return nil, 0, err
		}
		all, total = append(all, items...), n
		if next == "" || next == cursor || len(items) == 0 || len(all) >= limit {
			return all[:min(len(all), limit)], total, nil
		}
		cursor = next
	}
}

func executeSent(ctx context.Context, client recordsClient, s auth.Session, opts recordsOptions, out io.Writer) error {
	sum, err := client.History(ctx, s)
	if err != nil {
		return err
	}
	items, total, err := pages(opts.Limit, func(cursor string) ([]lafish.SentPacket, string, int, error) {
		l, err := client.Sent(ctx, s, lafish.RecordOptions{Status: siteStatus(opts.Status), Cursor: cursor})
		return l.Items, l.NextCursor, l.Total, err
	})
	if err != nil {
		return err
	}
	if opts.JSON {
		type item struct {
			lafish.SentPacket
			Link string `json:"link"`
		}
		list := make([]item, len(items))
		for i, p := range items {
			list[i] = item{p, packetLink(p.ID)}
		}
		return writeJSON(out, map[string]any{
			"origin": lafish.Origin(), "status": opts.Status, "total": total, "count": len(list),
			"sent_count": sum.InitiatedCount, "sent_amount": sum.SentAmount, "items": list,
		})
	}

	u := ui.For(out)
	fmt.Fprintf(out, "一共发过 %d 个，被领走 %s LDC%s\n", sum.InitiatedCount, u.Good(sanitizeText(sum.SentAmount, 24)), u.Dim("（不算三方积分和自己领的）"))
	if len(items) == 0 {
		fmt.Fprintln(out, u.Dim("没有这样的红包"))
		return nil
	}
	for _, p := range items {
		parts := []string{sentProgress(p)}
		if r := rewardText(p.Reward, p.Points, p.Funding); r != "" {
			parts = append(parts, r)
		}
		fmt.Fprintf(out, "%s %s %s  %s\n    %s\n", u.Dim(recordTime(p.CreatedAt)), u.Accent(sentStatus(p)),
			u.Bold(sanitizeText(p.Title, 80)), strings.Join(parts, " · "), u.Link(packetLink(p.ID)))
	}
	moreRecords(out, u, len(items), total)
	return nil
}

func executeReceived(ctx context.Context, client recordsClient, s auth.Session, opts recordsOptions, out io.Writer) error {
	sum, err := client.History(ctx, s)
	if err != nil {
		return err
	}
	items, total, err := pages(opts.Limit, func(cursor string) ([]lafish.Participation, string, int, error) {
		l, err := client.Joined(ctx, s, lafish.RecordOptions{Status: siteStatus(opts.Status), Cursor: cursor})
		return l.Items, l.NextCursor, l.Total, err
	})
	if err != nil {
		return err
	}
	if opts.JSON {
		type item struct {
			lafish.Participation
			Link string `json:"link"`
		}
		list := make([]item, len(items))
		for i, p := range items {
			list[i] = item{p, packetLink(joinedLine(p).packet.ID)}
		}
		return writeJSON(out, map[string]any{
			"origin": lafish.Origin(), "status": opts.Status, "total": total, "count": len(list),
			"joined_count": sum.ParticipatedCount, "received_amount": sum.ReceivedAmount, "items": list,
		})
	}

	u := ui.For(out)
	fmt.Fprintf(out, "一共参与 %d 个，领到 %s LDC%s\n", sum.ParticipatedCount, u.Good(sanitizeText(sum.ReceivedAmount, 24)), u.Dim("（含还没到账的，不算三方积分和自己发的）"))
	if len(items) == 0 {
		fmt.Fprintln(out, u.Dim("没有这样的记录"))
		return nil
	}
	for _, p := range items {
		l := joinedLine(p)
		result := u.Dim(l.result)
		if l.won {
			result = u.Good(l.result)
		}
		if l.paid != "" {
			paid := u.Dim(l.paid)
			if l.trouble {
				paid = u.Warn(l.paid)
			}
			result += " · " + paid
		}
		fmt.Fprintf(out, "%s %s  %s %s\n    %s\n", u.Dim(recordTime(l.at)), result,
			u.Bold(sanitizeText(l.packet.Title, 80)), u.Dim("来自 @"+sanitizeText(l.packet.Author.Username, 40)), u.Link(packetLink(l.packet.ID)))
	}
	moreRecords(out, u, len(items), total)
	return nil
}

func moreRecords(out io.Writer, u *ui.UI, shown, total int) {
	if total > shown {
		fmt.Fprintln(out, u.Dim(fmt.Sprintf("显示 %d 个，共 %d 个；用 --limit 看更多", shown, total)))
	}
}

func recordTime(iso string) string { return strings.TrimSpace(formatISO(iso)) }

// sentStatus words a packet's state as the site's own lists do.
func sentStatus(p lafish.SentPacket) string {
	switch {
	case p.Status == "draft" && p.ScheduledOpenAt != "":
		return "定时开放"
	case p.Status == "draft":
		return "草稿"
	case p.Draw != nil && p.Draw.State == "settling":
		return "开奖中"
	case p.Status == "active":
		return "进行中"
	case p.Stopped:
		return "已停用"
	case p.FundsStopped:
		return "余额不足已结束"
	case p.Status == "archived":
		return "已归档"
	case p.Draw != nil && p.Draw.State == "completed":
		return "已开奖"
	case p.Draw != nil && p.Draw.State == "empty":
		return "无人报名"
	case p.Draw == nil && p.PoolLeft == nil && p.ClaimedCount >= p.TotalCount:
		return "已领完"
	}
	return "已结束"
}

func sentProgress(p lafish.SentPacket) string {
	switch {
	case p.PoolLeft != nil: // a pool without shares: TotalCount is money there
		return fmt.Sprintf("%d 人领到 · 奖池剩 %s %s", p.ClaimedCount, sanitizeText(*p.PoolLeft, 24), packetUnit(p.Points))
	case p.Draw != nil && p.Draw.RegisteredCount != nil:
		if p.Draw.ParticipantLimit != nil {
			return fmt.Sprintf("已报名 %d/%d", *p.Draw.RegisteredCount, *p.Draw.ParticipantLimit)
		}
		return fmt.Sprintf("已报名 %d 人", *p.Draw.RegisteredCount)
	}
	return fmt.Sprintf("已领 %d/%d 份", p.ClaimedCount, p.TotalCount)
}

func rewardText(r *lafish.ActivityRewardSummary, points *lafish.ActivityPoints, funding string) string {
	if r == nil || r.TotalAmount == "" {
		return ""
	}
	text := "共 " + sanitizeText(r.TotalAmount, 24) + " " + packetUnit(points)
	if funding == "balance" {
		text += "（🐟额）"
	}
	return text
}

func packetUnit(p *lafish.ActivityPoints) string { return sanitizeText(lafish.UnitName(p), 20) }

// joined is one line of hb received.
type joined struct {
	packet  lafish.JoinedPacket
	at      string
	result  string
	won     bool
	paid    string
	trouble bool // the payment needs a look on the site
}

func joinedLine(p lafish.Participation) joined {
	if c := p.Claim; c != nil {
		l := joined{packet: c.Activity, at: c.ClaimedAt, won: true}
		l.result = "领到"
		if c.Amount != "" {
			l.result += " " + sanitizeText(c.Amount, 24) + " " + packetUnit(c.Activity.Points)
		}
		l.paid, l.trouble = paymentText(c.Payment, c.Self, c.Activity.Funding)
		return l
	}
	r := p.Registration
	if r == nil {
		return joined{result: "未知记录"}
	}
	l := joined{packet: r.Activity, at: r.RegisteredAt}
	switch r.Status {
	case "won":
		l.result, l.won = "中奖", true
		if r.Claim != nil {
			l.result += " " + sanitizeText(r.Claim.Amount, 24) + " " + packetUnit(r.Activity.Points)
			l.paid, l.trouble = paymentText(r.Claim.Payment, r.Claim.Self, r.Activity.Funding)
		}
	case "not_won":
		l.result = "未中奖"
	case "drawing":
		l.result = "开奖中"
	case "registered":
		l.result = "已报名"
		if r.DrawAt != "" {
			l.result += "，开奖 " + recordTime(r.DrawAt)
		}
	default:
		l.result = sanitizeText(r.Status, 20)
	}
	return l
}

// paymentText says how a share's payment stands, and whether it needs a look.
func paymentText(p *lafish.Payment, self bool, funding string) (text string, trouble bool) {
	switch {
	case self:
		return "自己领的，不另外发放", false
	case p == nil && funding == "balance":
		return "已进🐟额", false
	case p == nil:
		return "", false
	}
	switch p.Status {
	case "confirmed":
		return "已到账", false
	case "pending":
		return "待发放", false
	case "sending":
		return "发放中", false
	case "reconciling":
		return "核对中", false
	case "waiting":
		return "发放暂停", true
	case "attention":
		if p.ResendUntil != "" {
			return "发放异常，" + recordTime(p.ResendUntil) + " 前可到网页上重新发送", true
		}
		return "发放异常", true
	case "failed":
		return "发放失败，没有到账", true
	}
	return sanitizeText(p.Status, 20), true
}
