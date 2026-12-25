package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"hb/internal/ldc"
	"hb/internal/packet"
	"hb/internal/provider/lafish"
	"hb/internal/store"
	"hb/internal/ui"
)

// hb send makes 红包 on lafish: one from options, or many from a file.

const (
	sendModeUsage  = "玩法：拼手气 | 均分 | 自定义 | 限时开奖（默认拼手气）"
	sendPauseUsage = "两个红包之间隔多久开放"
)

type sendOptions struct {
	file, template, from, saveTemplate string
	title, source, mode, amount        string
	count, deadline                    string
	passwords, set                     []string
	check, draft, yes                  bool
	interval                           time.Duration
}

func newSendCmd() *cobra.Command {
	var o sendOptions
	cmd := &cobra.Command{
		Use:   "send",
		Short: "在 lafish 发红包，一个或者从文件批量发",
		Long: "在 lafish 发红包。先全部建成草稿，给你看清楚，你确认了才一个一个开放。\n" +
			"开放以后，没有人领过才能在网页上提前结束。\n\n" +
			"批量发用表格（.csv，或者用 Tab、| 分列的 .txt）或 .json，第一行是参数名，一行一个红包，一次最多 100 个：\n" +
			"  标题,总额,份数,口令\n" +
			"  第一个,10,20,\n" +
			"  第二个,5,10,恭喜发财大吉大利\n" +
			"每个红包都一样的参数写进模板（TOML），比如 来源 = \"🐟\"。全部参数用 hb send fields 看。\n" +
			"同一个参数以表格里的为准，其次是命令里的，再次是模板，最后是 --from 抄来的。空格子等于没写；写 - 是不要模板里的那一项。\n\n" +
			"没写口令就是直接领，谁都能领。默认不上广场。\n\n" +
			"断网、出错或者按了 Ctrl-C，用 hb send resume 接着发，不会重复。发完用 hb send export 导出链接、小程序或者实况图。\n\n" +
			"lafish 不让个人令牌发红包，要用 cookie 登录。平时用令牌的话，另开一个档案就行：\n" +
			"  hb login lafish --method ext --profile web\n" +
			"  hb send … --profile web",
		Example: "  hb send --title 晚上好 --amount 10 --count 20\n" +
			"  hb send --file 红包.csv --template 晚安.toml --check\n" +
			"  hb send --file 红包.csv --set 广场=是 --set \"等级=2 3 4\"\n" +
			"  hb send --from <我发过的红包> --title 再来一个\n" +
			"  hb send --from <我发过的红包> --save-template 晚安.toml",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return runSend(cmd, o) },
	}
	f := cmd.Flags()
	settingFlags(f, &o)
	f.StringVar(&o.saveTemplate, "save-template", "", "只把设置存成模板，不发；不存口令")
	f.BoolVar(&o.check, "check", false, "只检查，什么都不发")
	f.BoolVar(&o.draft, "draft", false, "只存成草稿，不开放")
	f.BoolVar(&o.yes, "yes", false, "不再询问；要先在 config.toml 里设上限")
	f.DurationVar(&o.interval, "interval", sendPause, sendPauseUsage)
	cmd.AddCommand(newSendFieldsCmd(), newSendStatusCmd(), newSendResumeCmd(), newSendExportCmd())
	return cmd
}

// settingFlags are the options that say what the 红包 are.
func settingFlags(f *pflag.FlagSet, o *sendOptions) {
	f.StringVar(&o.file, "file", "", "从表格批量发：.csv、.txt 或 .json")
	f.StringVar(&o.template, "template", "", "模板文件（TOML）")
	f.StringVar(&o.from, "from", "", "照着自己发过的一个红包的设置，口令也抄")
	f.StringVar(&o.title, "title", "", "标题")
	f.StringVar(&o.source, "source", "", "来源：🐟 | LDC | 积分:名称（默认 🐟）")
	f.StringVar(&o.mode, "mode", "", sendModeUsage)
	f.StringVar(&o.amount, "amount", "", "总额")
	f.StringVar(&o.count, "count", "", "份数")
	f.StringVar(&o.deadline, "deadline", "", "截止：24h、3d 或 \"2026-12-25 20:00\"（默认 24h）")
	f.StringArrayVar(&o.passwords, "password", nil, "口令，可以写多次；不写就是直接领")
	f.StringArrayVar(&o.set, "set", nil, "其他参数，名字=值，可以写多次")
}

func newSendFieldsCmd() *cobra.Command {
	return fieldsCmd("发红包的全部参数和能填什么", packet.Fields)
}

func fieldsCmd(short string, fields []packet.Field) *cobra.Command {
	return &cobra.Command{
		Use:   "fields",
		Short: short,
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			out := cmd.OutOrStdout()
			if flagJSON {
				type field struct {
					ID      string   `json:"id"`
					Names   []string `json:"names"`
					Values  string   `json:"values"`
					Default string   `json:"default,omitempty"`
					Note    string   `json:"note,omitempty"`
				}
				var fs []field
				for _, f := range fields {
					fs = append(fs, field(f))
				}
				return printJSON(out, fs)
			}
			u := ui.For(out)
			for _, f := range fields {
				line := u.Accent(f.Name()) + u.Dim(" "+f.ID) + "  " + f.Values
				if f.Default != "" {
					line += "（默认" + f.Default + "）"
				}
				fmt.Fprintln(out, line)
				if f.Note != "" {
					fmt.Fprintln(out, "    "+u.Dim(f.Note))
				}
			}
			fmt.Fprintln(out, u.Dim("\n表格里还可以加一列「模板」，写这一行用的模板文件，路径从表格所在的文件夹算"))
			return nil
		},
	}
}

func newSendStatusCmd() *cobra.Command {
	return statusCmd("hb send", func() (string, error) { return lafish.Origin(), nil })
}

// statusCmd lists a site's batches; command is the one it belongs to.
func statusCmd(command string, site func() (string, error)) *cobra.Command {
	return &cobra.Command{
		Use:   "status [批次号]",
		Short: "看发到哪了；不写批次号就列出最近的",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmd.OutOrStdout()
			origin, err := site()
			if err != nil {
				return err
			}
			if len(args) == 1 {
				b, err := loadBatchOf(origin, command, args[0])
				if err != nil {
					return err
				}
				if flagJSON {
					return printJSON(out, b.resultJSON())
				}
				showBatch(out, b)
				return nil
			}
			all, err := batchesOf(origin)
			if err != nil {
				return err
			}
			all = all[:min(len(all), 20)]
			if flagJSON {
				list := []any{}
				for _, b := range all {
					list = append(list, b.resultJSON())
				}
				return printJSON(out, list)
			}
			if len(all) == 0 {
				fmt.Fprintln(out, "还没有用 "+command+" 发过")
			}
			for _, b := range all {
				fmt.Fprintf(out, "%s  %s  @%s  %s\n", b.ID, b.Created.Local().Format("01-02 15:04"), oneLine(b.Username), b.summary())
			}
			return nil
		},
	}
}

func (b *sendBatch) summary() string {
	var parts []string
	opened, planned := "开放", "还没建"
	if b.Drip {
		opened, planned = "发了", "还没发"
	}
	for _, s := range []struct {
		say    string
		states []string
	}{{opened, []string{sendOpen}}, {"草稿", []string{sendDraft}}, {planned, []string{sendPlanned}}, {"结果不明", []string{sendMaking, sendOpening}}, {"没收", []string{sendFailed}}} {
		if n := b.count(s.states...); n > 0 {
			parts = append(parts, fmt.Sprintf("%s %d", s.say, n))
		}
	}
	return strings.Join(parts, " · ")
}

func showBatch(out io.Writer, b *sendBatch) {
	fmt.Fprintf(out, "%s  @%s  %s\n", b.ID, oneLine(b.Username), b.summary())
	for _, r := range b.Rows {
		say := map[string]string{sendPlanned: "还没建", sendMaking: "不知道建好没有", sendDraft: "草稿", sendOpening: "不知道开放了没有", sendOpen: "已开放", sendFailed: "lafish 没收"}[r.State]
		if b.Drip {
			say = map[string]string{sendPlanned: "还没发", sendOpening: "不知道发了没有", sendOpen: "发了", sendFailed: "Drip 没收"}[r.State]
		}
		line := fmt.Sprintf("  %s  %s %s  %s", oneLine(r.Title), r.Amount, currencyName(r.Currency), say)
		if r.Problem != "" {
			line += "：" + oneLine(r.Problem)
		}
		fmt.Fprintln(out, line)
		if r.ID != "" {
			fmt.Fprintln(out, "    "+b.link(r.ID))
		}
	}
}

func currencyName(c string) string {
	switch c {
	case "fish":
		return "🐟"
	case "ldc":
		return "LDC"
	case packet.Drip:
		return "雨额"
	}
	return oneLine(c)
}

// optionValues are the settings given as options.
func (o sendOptions) values() (packet.Values, error) {
	v := packet.Values{}
	for _, s := range o.set {
		if err := v.Set(s); err != nil {
			return nil, err
		}
	}
	for id, s := range map[string]string{"title": o.title, "source": o.source, "mode": o.mode, "amount": o.amount, "count": o.count, "deadline": o.deadline} {
		if s != "" {
			v[id] = s
		}
	}
	if len(o.passwords) > 0 {
		v["passwords"] = o.passwords
	}
	return v, nil
}

func readFile(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, packet.MaxFile+1))
}

func readTemplate(path string) (packet.Values, error) {
	raw, err := readFile(path)
	if err != nil {
		return nil, err
	}
	v, err := packet.ReadTemplate(raw)
	if err != nil {
		return nil, fmt.Errorf("%s：%w", filepath.Base(path), err)
	}
	return v, nil
}

// buildFunc makes a 红包 of its settings by one site's rules.
type buildFunc = func(int, packet.Values, time.Time) (packet.Packet, error)

// readPackets puts file, options, template and base together. Everything
// wrong in the whole file is said at once.
func readPackets(o sendOptions, base packet.Values, now time.Time, build buildFunc) ([]packet.Packet, error) {
	opts, err := o.values()
	if err != nil {
		return nil, err
	}
	common := packet.Values{}
	if o.template != "" {
		if common, err = readTemplate(o.template); err != nil {
			return nil, err
		}
	}
	rows := []packet.Row{{Values: packet.Values{}}}
	if o.file != "" {
		raw, err := readFile(o.file)
		if err != nil {
			return nil, err
		}
		if rows, err = packet.ReadRows(o.file, raw); err != nil {
			return nil, err
		}
	}
	var out []packet.Packet
	var bad []error
	own := map[string]packet.Values{}
	for _, r := range rows {
		where := ""
		if o.file != "" {
			where = fmt.Sprintf("第 %d 行", r.Line)
			if strings.HasSuffix(strings.ToLower(o.file), ".json") {
				where = fmt.Sprintf("第 %d 个", r.Line)
			}
		}
		t := common
		if name, ok := r.Values[packet.TemplateField].(string); ok {
			if !filepath.IsAbs(name) {
				name = filepath.Join(filepath.Dir(o.file), name)
			}
			if own[name] == nil {
				if own[name], err = readTemplate(name); err != nil {
					bad = append(bad, fmt.Errorf("%s：%w", where, err))
					continue
				}
			}
			t = own[name]
		}
		p, err := build(r.Line, base.Over(t).Over(opts).Over(r.Values), now)
		if err != nil {
			for _, l := range strings.Split(err.Error(), "\n") {
				if where != "" {
					l = where + l
				}
				bad = append(bad, errors.New(l))
			}
			continue
		}
		out = append(out, p)
	}
	return out, errors.Join(bad...)
}

// sendAccount is what the account has to send with.
type sendAccount struct {
	id, username string
	merchant     string
	fish         ldc.Amount
	systems      map[string]packet.System // by name, lower case, and by ID
}

func openSender(ctx context.Context) (lafishSession, error) {
	ls, err := claimSession(ctx)
	if err != nil {
		return ls, err
	}
	if ls.s.Token != "" {
		return ls, errors.New("lafish 不让个人令牌发红包，要用 cookie 登录。另开一个档案就行，令牌登录照旧：\n" +
			"  hb login lafish --method ext --profile web\n  hb send … --profile web")
	}
	return ls, nil
}

// checkAccount reads what these packets need of the account, and says all
// that is missing.
func checkAccount(ctx context.Context, ls lafishSession, ps []packet.Packet) (a sendAccount, err error) {
	me, err := ls.lf.GetViewer(ctx, ls.s)
	if err != nil {
		return a, err
	}
	a.id, a.username, a.systems = me.ID, me.Username, map[string]packet.System{}
	uses := func(funding string) bool {
		return slices.ContainsFunc(ps, func(p packet.Packet) bool { return p.Funding == funding })
	}
	var bad []error
	if slices.ContainsFunc(ps, func(p packet.Packet) bool {
		return p.Funding == packet.Fish || p.Has("pageUrl") || p.Has("convertToBalance")
	}) {
		terms, err := ls.lf.SendTerms(ctx, ls.s)
		if err != nil {
			return a, err
		}
		a.fish = ldc.Amount(terms.AvailableMinor)
		if uses(packet.Fish) && !terms.Fish {
			bad = append(bad, errors.New("lafish 的🐟额红包暂时关闭，换个来源才能发"))
		}
		for _, p := range ps {
			where := "「" + oneLine(p.Title) + "」"
			if p.Has("allowRaise") && !terms.Raise {
				bad = append(bad, errors.New(where+"lafish 的加注暂时关闭，去掉「允许加注」才能发"))
			}
			if p.Has("pageUrl") && !terms.Page {
				bad = append(bad, errors.New(where+"lafish 的附带网页暂时关闭，去掉「附带网页」才能发"))
			}
			// the site would take this one, and not do it
			if p.Has("convertToBalance") && terms.Convert == nil {
				bad = append(bad, errors.New(where+"lafish 现在没有开放失败改发🐟，去掉「没有账户改发🐟」才能发"))
			}
		}
	}
	if uses(packet.Merchant) {
		m, err := ls.lf.CurrentMerchant(ctx, ls.s)
		if err != nil {
			return a, err
		}
		switch {
		case m == nil:
			bad = append(bad, errors.New("这个账号还没有配置 LDC 商户，先在网页上配好，或者用 hb ldc link"))
		case m.CredentialVerification.Status == "rejected":
			bad = append(bad, errors.New("LDC 商户的 Client ID 或密钥没通过检查，先到网页上换好"))
		case m.PublicationEligibility.Reason == "MERCHANT_FUNDS_PAUSED":
			bad = append(bad, errors.New("LDC 商户的余额不足，lafish 已经暂停发放，先充值"))
		default:
			a.merchant = m.ID
		}
	}
	if uses(packet.Points) {
		keys, err := ls.lf.PointsKeys(ctx, ls.s)
		if err != nil {
			return a, err
		}
		names := map[string]int{}
		for _, k := range keys {
			names[strings.ToLower(k.System.Name)]++
		}
		for _, k := range keys {
			s := packet.System{ID: k.System.ID, Name: k.System.Name, Unit: k.System.Unit, Step: k.System.Step}
			if k.System.Status != "online" || k.Key.Status != "ok" {
				s.Step = -1 // known, and not to be used
			}
			a.systems[s.ID] = s
			if n := strings.ToLower(s.Name); names[n] == 1 {
				a.systems[n] = s
			}
		}
		for _, p := range ps {
			if p.Funding != packet.Points {
				continue
			}
			where := "「" + oneLine(p.Title) + "」"
			s, ok := a.system(p)
			switch {
			case !ok:
				bad = append(bad, fmt.Errorf("%s没有「%s」的密钥，或者有好几种同名的积分（可以写它的编号）；先在网页的三方积分里填好", where, oneLine(p.Points)))
			case s.Step < 0:
				bad = append(bad, fmt.Errorf("%s「%s」现在用不了：积分没有上线，或者你的密钥失效了", where, oneLine(p.Points)))
			default:
				if err := p.StepProblem(s); err != nil {
					bad = append(bad, fmt.Errorf("%s%w", where, err))
				}
			}
		}
	}
	return a, errors.Join(bad...)
}

func (a sendAccount) system(p packet.Packet) (packet.System, bool) {
	s, ok := a.systems[strings.ToLower(p.Points)]
	return s, ok
}

func (a sendAccount) currency(p packet.Packet) string {
	switch p.Funding {
	case packet.Fish:
		return "fish"
	case packet.Merchant:
		return "ldc"
	}
	s, _ := a.system(p)
	return s.Name
}

func (a sendAccount) body(p packet.Packet) map[string]any {
	s, _ := a.system(p)
	return p.Body(a.merchant, &s)
}

// totals adds up by currency what is still to open.
func (b *sendBatch) totals() (order []string, sum map[string]ldc.Amount) {
	sum = map[string]ldc.Amount{}
	for _, r := range b.Rows {
		if r.State == sendOpen || r.State == sendFailed {
			continue
		}
		if _, ok := sum[r.Currency]; !ok {
			order = append(order, r.Currency)
		}
		sum[r.Currency] += r.Amount
	}
	return order, sum
}

// withinLimits holds the batch to the caps in config.toml. Without asking,
// there must be caps.
func (b *sendBatch) withinLimits(unasked bool) error {
	c, err := store.Load()
	if err != nil {
		return err
	}
	// a batch taken up again has its own unsure openings in both sums
	already, err := openedOn(b.Origin, b.AccountID, time.Now())
	if err != nil {
		return err
	}
	for _, r := range b.Rows {
		if r.State == sendOpening && r.OpenedAt.Local().Format(time.DateOnly) == time.Now().Format(time.DateOnly) {
			already[r.Currency] -= r.Amount
		}
	}
	order, sum := b.totals()
	for _, cur := range order {
		var l store.SendLimit
		for name, x := range c.Send {
			if strings.EqualFold(name, cur) || cur == "fish" && name == "🐟" || cur == packet.Drip && name == "💧" {
				l = x
			}
		}
		name := currencyName(cur)
		if unasked && (l.Batch <= 0 || l.Daily <= 0) {
			return fmt.Errorf("--yes 要先在 config.toml 里给 %s 设上限：\n[send.%q]\nbatch = 20\ndaily = 50", name, cur)
		}
		if most := minor(l.Batch); l.Batch > 0 && sum[cur] > most {
			return fmt.Errorf("这次一共 %s %s，超过了你设的一次上限 %s", sum[cur], name, most)
		}
		if most := minor(l.Daily); l.Daily > 0 && already[cur]+sum[cur] > most {
			return fmt.Errorf("今天已经发了 %s %s，再发 %s 就超过你设的每天上限 %s", already[cur], name, sum[cur], most)
		}
	}
	return nil
}

func minor(x float64) ldc.Amount { return ldc.Amount(math.Round(x * 100)) }

// copied reads the settings --from names, and gives the session it used.
func copied(cmd *cobra.Command, o sendOptions) (ls lafishSession, base packet.Values, err error) {
	if o.from == "" {
		return ls, packet.Values{}, nil
	}
	id, err := resolvePacketRef(o.from)
	if err != nil {
		return ls, nil, err
	}
	if ls, err = openSender(cmd.Context()); err != nil {
		return ls, nil, err
	}
	old, err := ls.lf.OwnPacket(cmd.Context(), ls.s, id)
	if err != nil {
		return ls, nil, fmt.Errorf("读不到这个红包（只能抄自己发的）：%s", sendProblem(err))
	}
	base, left, err := packet.From(old.Config)
	if len(left) > 0 {
		fmt.Fprintf(cmd.ErrOrStderr(), "没有抄：%s\n", strings.Join(left, "、"))
	}
	return ls, base, err
}

func runSend(cmd *cobra.Command, o sendOptions) error {
	ctx, out := cmd.Context(), cmd.OutOrStdout()
	if o.check && (o.yes || o.draft) || o.saveTemplate != "" && (o.file != "" || o.check || o.draft || o.yes) {
		return errors.New("--check 和 --save-template 都不发红包，不能和发送的选项一起用")
	}
	if o.file == "" && o.from == "" && o.template == "" && o.title == "" && len(o.set) == 0 {
		return errors.New("至少写上 --title、--amount 和 --count，或者用 --file 批量发；hb send --help 有例子")
	}
	if !o.check && o.saveTemplate == "" && !o.yes && (flagJSON || !interactive()) {
		return errors.New("要你确认：在终端里运行，或者加 --yes；只想检查用 --check")
	}
	if o.interval < 0 {
		return errors.New("--interval 不能是负数")
	}
	ls, base, err := copied(cmd, o)
	if err != nil {
		return err
	}
	if o.saveTemplate != "" {
		return saveTemplate(o, base, out)
	}
	ps, err := readPackets(o, base, time.Now(), packet.Build)
	if err != nil {
		return err
	}
	if ls.lf == nil {
		if ls, err = openSender(ctx); err != nil {
			return err
		}
	}
	a, err := checkAccount(ctx, ls, ps)
	if err != nil {
		return err
	}
	b := &sendBatch{ID: newBatchID(time.Now()), Created: time.Now(), AccountID: a.id, Username: a.username, DraftOnly: o.draft, Origin: lafish.Origin()}
	if b.Profile, err = profileName(); err != nil {
		return err
	}
	if o.file != "" {
		// what the rows came from, to make them again if this is cut short
		if b.File, err = filepath.Abs(o.file); err != nil {
			return err
		}
	}
	bodies := map[int]map[string]any{}
	for i, p := range ps {
		bodies[i] = a.body(p)
		b.Rows = append(b.Rows, sendRow{Line: p.Line, Title: p.Title, Currency: a.currency(p), Amount: p.Total, Count: p.Count,
			RequestID: lafish.NewRequestID(), Digest: packet.Digest(bodies[i]), State: sendPlanned})
	}
	if !o.draft {
		if err := b.withinLimits(o.yes); err != nil {
			return err
		}
	}
	_, sum := b.totals()
	short := !o.draft && sum["fish"] > a.fish
	if !flagJSON {
		showPlan(out, ps, a, b, sum)
	}
	if short {
		return fmt.Errorf("🐟不够：要 %s，可用 %s", sum["fish"], a.fish)
	}
	if o.check {
		if flagJSON {
			return printJSON(out, b.resultJSON())
		}
		fmt.Fprintln(out, "检查过了，什么都没有发")
		return nil
	}
	if !o.yes {
		question, yes := fmt.Sprintf("发这 %d 个红包吗？", len(ps)), "发"
		if o.draft {
			question, yes = fmt.Sprintf("存 %d 个草稿吗？", len(ps)), "存"
		}
		if err := ask(question, yes); err != nil {
			return err
		}
	}
	return b.run(cmd, ls, bodies, o.yes, o.interval)
}

func showPlan(out io.Writer, ps []packet.Packet, a sendAccount, b *sendBatch, sum map[string]ldc.Amount) {
	u := ui.For(out)
	fmt.Fprintf(out, "用 %s 发：\n", u.Accent("@"+oneLine(a.username)))
	open := 0
	for i, p := range ps {
		take := "口令领"
		if p.Open {
			take, open = "直接领", open+1
		}
		mode := map[string]string{"random": "拼手气", "fixed": "均分", "custom": "自定义", "timed_draw": "限时开奖"}[p.Mode]
		notes := append([]string{mode, take, p.Ends + "截止"}, p.Notes...)
		if p.Square {
			notes = append(notes, "上广场")
		}
		fmt.Fprintf(out, "%3d. %s  %s %s / %d 份\n     %s\n", i+1, u.Accent(oneLine(p.Title)), p.Total, currencyName(b.Rows[i].Currency), p.Count, u.Dim(strings.Join(notes, " · ")))
	}
	order, _ := b.totals()
	for _, c := range order {
		line := fmt.Sprintf("合计 %s %s", sum[c], currencyName(c))
		if c == "fish" {
			line += fmt.Sprintf("，可用 %s", a.fish)
		} else {
			line += "，余额 hb 查不到，不够的话会发到一半停下"
		}
		fmt.Fprintln(out, line)
	}
	if open > 0 {
		fmt.Fprintf(out, "其中 %d 个没有口令，拿到链接就能领\n", open)
	}
	fmt.Fprintln(out, u.Dim("开放以后，没有人领过才能提前结束"))
}

// run makes the drafts and opens them, and says how to go on when it stops.
func (b *sendBatch) run(cmd *cobra.Command, ls lafishSession, bodies map[int]map[string]any, yes bool, interval time.Duration) error {
	ctx, out := cmd.Context(), cmd.OutOrStdout()
	news := out
	if flagJSON {
		news = cmd.ErrOrStderr()
	}
	if err := b.save(); err != nil {
		return err
	}
	err := b.makeDrafts(ctx, ls, bodies, news)
	if failed := b.count(sendFailed); err == nil && failed > 0 && !b.DraftOnly && b.count(sendDraft, sendOpening) > 0 {
		if yes {
			err = fmt.Errorf("有 %d 个没建成，其余的先留作草稿，没有开放", failed)
		} else {
			err = ask(fmt.Sprintf("有 %d 个没建成。先开放建好的 %d 个吗？", failed, b.count(sendDraft, sendOpening)), "开放")
		}
	}
	if err == nil && !b.DraftOnly {
		err = b.openDrafts(ctx, ls, interval, news)
	}
	if flagJSON {
		if perr := printJSON(out, b.resultJSON()); err == nil {
			err = perr
		}
	} else {
		fmt.Fprintf(out, "批次 %s：%s\n", b.ID, b.summary())
		if b.DraftOnly && err == nil {
			for _, r := range b.Rows {
				if r.State == sendDraft {
					fmt.Fprintf(out, "  %s  %s\n", oneLine(r.Title), packetLink(r.ID))
				}
			}
		}
	}
	if err == nil && !flagJSON && b.count(sendOpen) > 0 {
		fmt.Fprintf(cmd.ErrOrStderr(), "分享：hb send export %s --as 实况图 --copy（格式看 --help）\n", b.ID)
	}
	left := b.count(sendPlanned, sendMaking, sendDraft, sendOpening)
	if left > 0 && (err != nil || b.DraftOnly) {
		fmt.Fprintf(cmd.ErrOrStderr(), "接着发：hb send resume %s\n", b.ID)
	}
	if err == nil && b.count(sendFailed) > 0 {
		err = fmt.Errorf("有 %d 个 lafish 没收，改好以后另外发", b.count(sendFailed))
	}
	return err
}

func saveTemplate(o sendOptions, base packet.Values, out io.Writer) error {
	opts, err := o.values()
	if err != nil {
		return err
	}
	common := packet.Values{}
	if o.template != "" {
		if common, err = readTemplate(o.template); err != nil {
			return err
		}
	}
	v := base.Over(common).Over(opts)
	if err := writeNew(o.saveTemplate, packet.WriteTemplate(v)); err != nil {
		return err
	}
	fmt.Fprintf(out, "存好了：%s\n", o.saveTemplate)
	if v["passwords"] != nil {
		fmt.Fprintln(out, "口令没有存进去：两个红包用同一个口令，会一起被匹配到")
	}
	return nil
}

func newSendResumeCmd() *cobra.Command {
	var o sendOptions
	cmd := &cobra.Command{
		Use:   "resume <批次号>",
		Short: "接着发没发完的一批",
		Long: "接着发没发完的一批。已经开放的不会再发；不知道成没成的，先向 lafish 问清楚。\n" +
			"有草稿还没建的，hb 要重新读一遍原来的文件，所以要带上当时的 --template、--set 等选项。内容和当时不一样就不发。",
		Example: "  hb send resume 261221-1a2b3c\n  hb send resume 261221-1a2b3c --template 晚安.toml",
		Args:    cobra.ExactArgs(1),
		RunE:    func(cmd *cobra.Command, args []string) error { return resumeSend(cmd, args[0], o) },
	}
	f := cmd.Flags()
	settingFlags(f, &o)
	f.BoolVar(&o.yes, "yes", false, "不再询问；要先在 config.toml 里设上限")
	f.DurationVar(&o.interval, "interval", sendPause, sendPauseUsage)
	return cmd
}

func resumeSend(cmd *cobra.Command, id string, o sendOptions) error {
	b, err := loadBatch(id)
	if err != nil {
		return err
	}
	if !o.yes && (flagJSON || !interactive()) {
		return errors.New("要你确认：在终端里运行，或者加 --yes")
	}
	if o.interval < 0 {
		return errors.New("--interval 不能是负数")
	}
	b.DraftOnly = false
	if b.count(sendPlanned, sendMaking, sendDraft, sendOpening) == 0 {
		fmt.Fprintln(cmd.OutOrStdout(), "这一批已经发完了")
		return nil
	}
	ctx := cmd.Context()
	ls, err := openSender(ctx)
	if err != nil {
		return err
	}
	me, err := ls.lf.GetViewer(ctx, ls.s)
	if err != nil {
		return err
	}
	if me.ID != b.AccountID {
		return fmt.Errorf("这一批是 @%s 发的（档案 %s），现在登录的是 @%s，换回那个账号：--profile %s", oneLine(b.Username), b.Profile, oneLine(me.Username), b.Profile)
	}
	bodies := map[int]map[string]any{}
	if b.count(sendPlanned, sendMaking) > 0 {
		if bodies, err = b.remake(cmd, ls, o); err != nil {
			return err
		}
	}
	if err := b.withinLimits(o.yes); err != nil {
		return err
	}
	if !o.yes {
		showBatch(cmd.OutOrStdout(), b)
		order, sum := b.totals()
		for _, c := range order {
			fmt.Fprintf(cmd.OutOrStdout(), "还要开放 %s %s\n", sum[c], currencyName(c))
		}
		if err := ask("接着发吗？", "发"); err != nil {
			return err
		}
	}
	return b.run(cmd, ls, bodies, o.yes, o.interval)
}

// remake builds again the drafts that were not made, and refuses when they
// are not what they were: the same request must be for the same packet.
func (b *sendBatch) remake(cmd *cobra.Command, ls lafishSession, o sendOptions) (map[int]map[string]any, error) {
	if o.file == "" {
		o.file = b.File
	}
	_, base, err := copied(cmd, o)
	if err != nil {
		return nil, err
	}
	ps, err := readPackets(o, base, time.Now(), packet.Build)
	if err != nil {
		return nil, err
	}
	a, err := checkAccount(cmd.Context(), ls, ps)
	if err != nil {
		return nil, err
	}
	bodies := map[int]map[string]any{}
	for i, r := range b.Rows {
		if r.State != sendPlanned && r.State != sendMaking {
			continue
		}
		if len(ps) == len(b.Rows) {
			bodies[i] = a.body(ps[i])
		}
		if packet.Digest(bodies[i]) != r.Digest {
			return nil, fmt.Errorf("「%s」和当时的内容不一样（文件、模板或者选项变了，或者换了商户），没法接着发。用当时的内容再试；建好的草稿可以到网页上开放", oneLine(r.Title))
		}
	}
	return bodies, nil
}
