package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"hb/internal/auth"
	"hb/internal/provider"
	"hb/internal/provider/lafish"
	"hb/internal/ui"
)

type squareClient interface {
	ListSquare(ctx context.Context, s auth.Session, opts lafish.SquareOptions) (lafish.DiscoveryList, error)
}

type squareOptions struct {
	Status string
	Type   string
	Limit  int
	JSON   bool
}

func newSquareCmd() *cobra.Command {
	var opts squareOptions
	cmd := &cobra.Command{
		Use:     "square",
		Aliases: []string{"ls"},
		Short:   "看一眼 lafish 红包广场",
		Long: `看一眼 lafish 红包广场，只列出来，不领取。要一直盯着用 hb watch。

不登录也能看；登录了会标出你领过或报过名的。`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			opts.JSON = flagJSON
			if !slices.Contains([]string{"active", "upcoming", "ended", "all"}, opts.Status) {
				return errors.New("--status 只能是 active、upcoming、ended 或 all")
			}
			if !slices.Contains([]string{"all", "ldc", "fixed", "custom", "random", "timed_draw"}, opts.Type) {
				return errors.New("--type 只能是 all、ldc、fixed、custom、random 或 timed_draw")
			}
			if opts.Limit < 1 {
				return errors.New("--limit 至少是 1")
			}
			ls, err := publicSession(cmd.Context())
			if err != nil {
				return err
			}
			return executeSquare(cmd.Context(), ls.lf, ls.s, opts, cmd.OutOrStdout())
		},
	}
	cmd.Flags().StringVar(&opts.Status, "status", "active", "状态：active 进行中 | upcoming 快开了 | ended 结束了 | all")
	cmd.Flags().StringVar(&opts.Type, "type", "all", "类型：all | ldc | fixed | custom | random | timed_draw")
	cmd.Flags().IntVar(&opts.Limit, "limit", 30, "最多看几个")
	return cmd
}

// publicSession is the saved lafish login, or none: for what anyone may see.
func publicSession(ctx context.Context) (lafishSession, error) {
	ls, err := claimSession(ctx)
	if !errors.Is(err, auth.ErrNoSession) {
		return ls, err
	}
	p, err := provider.Get("lafish")
	if err != nil {
		return lafishSession{}, err
	}
	lf, ok := p.(*lafish.Lafish)
	if !ok {
		return lafishSession{}, errors.New("lafish provider unavailable")
	}
	site, err := lf.SiteKey()
	return lafishSession{lf, auth.Session{Site: site}}, err
}

func executeSquare(ctx context.Context, client squareClient, ses auth.Session, opts squareOptions, out io.Writer) error {
	var items []lafish.DiscoveryCard
	total, cursor := 0, ""
	for {
		page, err := client.ListSquare(ctx, ses, lafish.SquareOptions{Status: opts.Status, Type: opts.Type, Cursor: cursor})
		if err != nil {
			return err
		}
		total = page.Total
		items = append(items, page.Items...)
		cursor = page.NextCursor
		if cursor == "" || len(page.Items) == 0 || len(items) >= opts.Limit {
			break
		}
	}
	items = items[:min(len(items), opts.Limit)]

	if opts.JSON {
		type jsonItem struct {
			lafish.DiscoveryCard
			Link string `json:"link"`
		}
		wrapped := make([]jsonItem, len(items))
		for i, it := range items {
			wrapped[i] = jsonItem{DiscoveryCard: it, Link: it.Link()}
		}
		return json.NewEncoder(out).Encode(map[string]any{
			"origin": lafish.Origin(),
			"status": opts.Status,
			"type":   opts.Type,
			"total":  total,
			"count":  len(wrapped),
			"items":  wrapped,
		})
	}

	u := ui.For(out)
	if len(items) == 0 {
		fmt.Fprintln(out, u.Dim("广场上现在没有这样的红包"))
		return nil
	}
	fmt.Fprintf(out, "共 %d 个，显示 %d 个\n", total, len(items))
	for i, c := range items {
		tags := squareCardTags(c)
		author := sanitizeText(c.Author.Username, 60)
		if author != "" {
			author = "@" + author
		}
		fmt.Fprintf(out, "%2d. %s  %s\n", i+1, u.Bold(sanitizeText(c.Title, 80)), strings.Join(tags, " · "))
		meta := []string{}
		if author != "" {
			meta = append(meta, author)
		}
		if q := squareQuantitySummary(c); q != "" {
			meta = append(meta, q)
		}
		if r := squareRewardSummary(c); r != "" {
			meta = append(meta, r)
		}
		if s := c.ScopeSummary(); s != "" {
			meta = append(meta, s)
		}
		if len(meta) > 0 {
			fmt.Fprintf(out, "    %s\n", strings.Join(meta, " | "))
		}
		fmt.Fprintf(out, "    %s\n", c.Link())
	}
	return nil
}

func squareCardTags(c lafish.DiscoveryCard) []string {
	var tags []string
	switch c.ParticipationMode {
	case "direct":
		if c.IsTimedDraw() {
			tags = append(tags, "限时开奖")
		} else {
			tags = append(tags, "直接领")
		}
	case "password":
		tags = append(tags, "口令")
	case "code":
		tags = append(tags, "代码判定")
	default:
		if c.ParticipationMode != "" {
			tags = append(tags, sanitizeText(c.ParticipationMode, 20))
		}
	}
	if c.HumanCheck {
		m := sanitizeText(c.HumanCheckMethod, 20)
		if m == "" {
			m = "人机验证"
		}
		tags = append(tags, "验证:"+m)
	}
	if c.Funding == "balance" {
		tags = append(tags, "🐟额")
	} else if c.Funding == "points" && c.Points != nil && c.Points.Name != "" {
		tags = append(tags, sanitizeText(c.Points.Name, 20))
	} else {
		tags = append(tags, "LDC")
	}
	if c.MyClaim != nil {
		tags = append(tags, "已领")
	} else if c.MyRegistration != nil {
		tags = append(tags, "已报名")
	}
	if c.Stopped || c.FundsStopped {
		tags = append(tags, "已停发")
	}
	return tags
}

func squareQuantitySummary(c lafish.DiscoveryCard) string {
	if c.IsTimedDraw() && c.Draw != nil {
		if c.Draw.RegisteredCount != nil && c.Draw.ParticipantLimit != nil {
			return fmt.Sprintf("已报名 %d/%d", *c.Draw.RegisteredCount, *c.Draw.ParticipantLimit)
		}
		if c.Draw.RegisteredCount != nil {
			return fmt.Sprintf("已报名 %d 人", *c.Draw.RegisteredCount)
		}
		return "定时开奖"
	}
	switch c.Quantity.Mode {
	case "exact":
		return fmt.Sprintf("剩 %d/%d 份", c.Quantity.Remaining, c.Quantity.Total)
	case "pool":
		if c.Quantity.Left != "" {
			return fmt.Sprintf("奖池剩 %s %s", c.Quantity.Left, sanitizeText(c.Unit(), 20))
		}
	case "fuzzy":
		switch c.Quantity.Level {
		case "plenty":
			return "余量充足"
		case "limited":
			return "余量不多"
		case "low":
			return "所剩无几"
		case "empty":
			return "已领完"
		}
	case "availability":
		if c.Quantity.Available != nil && !*c.Quantity.Available {
			return "已领完"
		}
		return "可领取"
	}
	return ""
}

func squareRewardSummary(c lafish.DiscoveryCard) string {
	if c.Reward == nil {
		return ""
	}
	unit := sanitizeText(c.Unit(), 20)
	if c.Reward.TotalAmount != "" {
		return fmt.Sprintf("共 %s %s", c.Reward.TotalAmount, unit)
	}
	if c.Reward.UnitAmount != "" {
		return fmt.Sprintf("每份 %s %s", c.Reward.UnitAmount, unit)
	}
	return ""
}
