package cmd

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"hb/internal/auth"
	"hb/internal/httpx"
	"hb/internal/ldc"
	"hb/internal/packet"
	"hb/internal/provider/drip"
	"hb/internal/provider/lafish"
	"hb/internal/ui"
)

// hb drip send makes 红包 on Drip from the same tables as hb send. Drip has no
// drafts: a request sends. Each packet has its own request ID, written down
// before it goes out, and the site makes one packet of it however often it
// arrives; so what is in doubt is simply asked again.

const (
	dripSendCmd    = "hb drip send"
	dripModeUsage  = "玩法：拼手气 | 均分（默认拼手气）"
	dripPauseUsage = "两个红包之间隔多久发"
)

// dripPause is between two packets, dripAgain before the same one is asked
// again; tests shorten them.
var (
	dripPause = 500 * time.Millisecond
	dripAgain = 2 * time.Second
)

func newDripSendCmd() *cobra.Command {
	var o sendOptions
	cmd := &cobra.Command{
		Use:   "send",
		Short: "在 Drip 发红包，一个或者从文件批量发",
		Long: "在 Drip 发红包。先把整批检查一遍，给你看清楚，你确认了才一个一个发。\n" +
			"Drip 没有草稿，发出去就能领；想晚点开抢，写上「定时开放」。\n\n" +
			"批量发用的表格和 hb send 一样（.csv、.txt 或 .json），第一行是参数名，一行一个红包，一次最多 100 个：\n" +
			"  标题,总额,份数,口令\n" +
			"  第一个,10,20,\n" +
			"  第二个,5,10,恭喜发财大吉大利\n" +
			"每个红包都一样的参数写进模板（TOML）。全部参数用 hb drip send fields 看；lafish 有而 Drip 没有的参数会直接说出来，不会当没看见。\n" +
			"同一个参数以表格里的为准，其次是命令里的，最后是模板。空格子等于没写；写 - 是不要模板里的那一项。\n\n" +
			"没写口令就是直接领，谁都能领。默认不上广场，也不要人机验证。\n\n" +
			"断网、出错或者按了 Ctrl-C，用 hb drip send resume 接着发，不会重复。发完用 hb drip send export 导出链接。\n\n" +
			"登录用个人令牌（hb login drip --method token），建的时候要打开「发红包」并填每日上限。令牌只能发雨额，LDC 和三方积分红包要用网页登录的 cookie。",
		Example: "  hb drip send --title 晚上好 --amount 10 --count 20\n" +
			"  hb drip send --file 红包.csv --template 晚安.toml --check\n" +
			"  hb drip send --file 红包.csv --set 广场=是 --set 最低等级=2",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return runDripSend(cmd, o) },
	}
	f := cmd.Flags()
	dripSettingFlags(f, &o)
	f.StringVar(&o.saveTemplate, "save-template", "", "只把设置存成模板，不发；不存口令")
	f.BoolVar(&o.check, "check", false, "只检查，什么都不发")
	f.BoolVar(&o.yes, "yes", false, "不再询问；要先在 config.toml 里设上限")
	f.DurationVar(&o.interval, "interval", dripPause, dripPauseUsage)
	cmd.AddCommand(fieldsCmd("在 Drip 发红包的全部参数和能填什么", packet.DripFields), statusCmd(dripSendCmd, dripOrigin), newDripResumeCmd(), newDripExportCmd())
	return cmd
}

func dripSettingFlags(f *pflag.FlagSet, o *sendOptions) {
	f.StringVar(&o.file, "file", "", "从表格批量发：.csv、.txt 或 .json")
	f.StringVar(&o.template, "template", "", "模板文件（TOML）")
	f.StringVar(&o.title, "title", "", "标题")
	f.StringVar(&o.source, "source", "", "来源：雨额 | LDC | 积分:名称（默认雨额）")
	f.StringVar(&o.mode, "mode", "", dripModeUsage)
	f.StringVar(&o.amount, "amount", "", "总额")
	f.StringVar(&o.count, "count", "", "份数")
	f.StringVar(&o.deadline, "deadline", "", "开抢后多久截止：1h | 6h | 24h | 3d | 7d（默认 24h）")
	f.StringArrayVar(&o.passwords, "password", nil, "口令，可以写多次；不写就是直接领")
	f.StringArrayVar(&o.set, "set", nil, "其他参数，名字=值，可以写多次")
}

func dripOrigin() (string, error) {
	d, err := dripSite()
	if err != nil {
		return "", err
	}
	return d.BaseURL, nil
}

// dripSender is the site, the login, and who it is.
type dripSender struct {
	d  *drip.Drip
	s  auth.Session
	me drip.Me

	systems []drip.System // read when a packet is in 三方积分
}

// prepare reads what these packets need besides 雨额, and says what is missing.
func (a *dripSender) prepare(ctx context.Context, ps []packet.Packet, sending bool) error {
	var checks []string
	points := false
	for _, p := range ps {
		points = points || p.Funding == packet.Points
		if c, ok := p.DripBody("")["checks"].([]string); ok {
			checks = append(checks, c...)
		}
	}
	var bad []error
	if len(checks) > 0 && sending {
		on, err := a.d.Checks(ctx)
		if err != nil {
			return err
		}
		slices.Sort(checks)
		for _, c := range slices.Compact(checks) {
			if !slices.Contains(on, c) {
				bad = append(bad, fmt.Errorf("人机验证 %s 现在没有开，能用的有：%s", c, oneLine(strings.Join(on, " "))))
			}
		}
	}
	if !points {
		return errors.Join(bad...)
	}
	if a.s.Token != "" {
		return errors.Join(append(bad, errDripToken)...)
	}
	var err error
	if a.systems, err = a.d.Systems(ctx, a.s); err != nil {
		return err
	}
	for _, p := range ps {
		if p.Funding != packet.Points {
			continue
		}
		where := "「" + oneLine(p.Title) + "」"
		s, ok := a.system(p)
		switch {
		case !ok:
			bad = append(bad, fmt.Errorf("%s没有「%s」这种积分，或者有好几种同名的；用 hb drip points 看", where, oneLine(p.Points)))
		case s.Account == nil:
			bad = append(bad, fmt.Errorf("%s还没有存「%s」的密钥，先在网页发红包的地方填好", where, oneLine(s.Name)))
		default:
			p.Mode = "random" // 均分 need not come out even here
			if err := p.StepProblem(packet.System{Unit: s.Unit, Step: s.Step}); err != nil {
				bad = append(bad, fmt.Errorf("%s%w", where, err))
			}
		}
	}
	return errors.Join(bad...)
}

// system is the 三方积分 a packet names, by its ID or its only name.
func (a dripSender) system(p packet.Packet) (s drip.System, ok bool) {
	for _, x := range a.systems {
		if x.ID == p.Points {
			return x, true
		}
	}
	for _, x := range a.systems {
		if strings.EqualFold(x.Name, p.Points) {
			if ok {
				return s, false
			}
			s, ok = x, true
		}
	}
	return s, ok
}

func (a dripSender) body(p packet.Packet) map[string]any {
	s, _ := a.system(p)
	return p.DripBody(s.ID)
}

func (a dripSender) currency(p packet.Packet) string {
	switch p.Funding {
	case packet.Merchant:
		return "ldc"
	case packet.Points:
		s, _ := a.system(p)
		return s.Name
	}
	return packet.Drip
}

var errDripToken = errors.New("令牌只能发雨额红包。发 LDC 和三方积分要用网页登录的 cookie，另开一个档案就行：\n" +
	"  hb login drip --method clean --profile web\n  hb drip send … --profile web")

func openDripSender(ctx context.Context) (a dripSender, err error) {
	if a.d, a.s, err = openDrip(); err != nil {
		return a, err
	}
	a.me, err = a.d.GetMe(ctx, a.s)
	return a, err
}

func (a dripSender) id() string { return strconv.FormatInt(a.me.User.ID, 10) }

// refuses says all that keeps this account from sending what is left of b.
func (a dripSender) refuses(b *sendBatch) error {
	var bad []error
	if x := a.me.Banned; x != nil {
		bad = append(bad, errors.New("这个号在 Drip 被封了，不能发红包："+oneLine(x.Reason)))
	}
	order, sum := b.totals()
	t := a.me.Token
	if a.s.Token != "" && slices.Contains(order, "ldc") {
		bad = append(bad, errDripToken)
	}
	need := sum[packet.Drip]
	if need == 0 {
		return errors.Join(bad...)
	}
	if t != nil && !t.Send {
		bad = append(bad, errors.New("这个令牌不能发红包：到 "+drip.TokenPage+" 建一个打开了「发红包」的，再运行 hb login drip --method token"))
	}
	if a.me.Owed != nil {
		bad = append(bad, fmt.Errorf("有争议没还清，还差 %s，还清前不能发", *a.me.Owed))
	}
	// one whose answer was lost may be paid for already: the site knows
	for _, r := range b.Rows {
		if r.State == sendOpening && r.Currency == packet.Drip {
			need -= r.Amount
		}
	}
	free, err := ldc.ParseAmount(a.me.Balance)
	if err != nil {
		free = 0 // 0.00 is no amount to pay, but it is a balance
	}
	if a.me.Held != nil {
		if held, err := ldc.ParseAmount(*a.me.Held); err == nil {
			free -= held
		}
	}
	if need > max(free, 0) {
		bad = append(bad, fmt.Errorf("雨额不够：要 %s，可用 %s", need, max(free, 0)))
	}
	if t != nil && t.Send && t.Limit != nil {
		limit, err := ldc.ParseAmount(*t.Limit)
		if err != nil {
			return errors.New("drip: 看不懂令牌的每日上限")
		}
		sent, _ := ldc.ParseAmount(t.SentToday)
		if sent+need > limit {
			bad = append(bad, fmt.Errorf("超过了令牌的每日上限：上限 %s，今天发了 %s，这次要 %s", limit, sent, need))
		}
	}
	return errors.Join(bad...)
}

func runDripSend(cmd *cobra.Command, o sendOptions) error {
	ctx, out := cmd.Context(), cmd.OutOrStdout()
	if o.check && o.yes || o.saveTemplate != "" && (o.file != "" || o.check || o.yes) {
		return errors.New("--check 和 --save-template 都不发红包，不能和发送的选项一起用")
	}
	if o.file == "" && o.template == "" && o.title == "" && len(o.set) == 0 {
		return errors.New("至少写上 --title、--amount 和 --count，或者用 --file 批量发；hb drip send --help 有例子")
	}
	if !o.check && o.saveTemplate == "" && !o.yes && (flagJSON || !interactive()) {
		return errors.New("要你确认：在终端里运行，或者加 --yes；只想检查用 --check")
	}
	if o.interval < 0 {
		return errors.New("--interval 不能是负数")
	}
	if o.saveTemplate != "" {
		return saveTemplate(o, packet.Values{}, out)
	}
	now := time.Now()
	ps, err := readPackets(o, packet.Values{}, now, packet.BuildDrip)
	if err != nil {
		return err
	}
	a, err := openDripSender(ctx)
	if err != nil {
		return err
	}
	if err := a.prepare(ctx, ps, true); err != nil {
		return err
	}
	links := map[any]bool{}
	for _, p := range ps {
		if link := p.DripBody("")["link"]; link != nil {
			if links[link] {
				return fmt.Errorf("自选链接 %v 写了不止一次，每个红包要不一样", link)
			}
			links[link] = true
		}
	}
	b := &sendBatch{ID: newBatchID(now), Created: now, AccountID: a.id(), Username: a.me.User.Username, Origin: a.d.BaseURL, Drip: true}
	if b.Profile, err = profileName(); err != nil {
		return err
	}
	if o.file != "" {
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
	if err := b.withinLimits(o.yes); err != nil {
		return err
	}
	if !flagJSON {
		showDripPlan(out, ps, a, b)
	}
	if err := a.refuses(b); err != nil {
		return err
	}
	if o.check {
		if flagJSON {
			return printJSON(out, b.resultJSON())
		}
		fmt.Fprintln(out, "检查过了，什么都没有发")
		return nil
	}
	if !o.yes {
		if err := ask(fmt.Sprintf("发这 %d 个红包吗？", len(ps)), "发"); err != nil {
			return err
		}
	}
	return b.runDrip(cmd, a, bodies, o.interval)
}

func showDripPlan(out io.Writer, ps []packet.Packet, a dripSender, b *sendBatch) {
	u := ui.For(out)
	fmt.Fprintf(out, "用 %s 在 Drip 发：\n", u.Accent("@"+oneLine(a.me.User.Username)))
	open := 0
	for i, p := range ps {
		take := "口令领"
		if p.Open {
			take, open = "直接领", open+1
		}
		mode := map[string]string{"random": "拼手气", "fixed": "均分"}[p.Mode]
		notes := append([]string{mode, take, p.Ends + "截止"}, p.Notes...)
		if p.Square {
			notes = append(notes, "上广场")
		}
		fmt.Fprintf(out, "%3d. %s  %s %s / %d 份\n     %s\n", i+1, u.Accent(oneLine(p.Title)), p.Total, currencyName(b.Rows[i].Currency), p.Count, u.Dim(strings.Join(notes, " · ")))
	}
	order, sum := b.totals()
	for _, c := range order {
		line := fmt.Sprintf("合计 %s %s", sum[c], currencyName(c))
		if c == packet.Drip {
			line += "，现在有 " + a.me.Balance
			if a.me.Held != nil {
				line += "，其中冻结 " + *a.me.Held
			}
		} else if c == "ldc" {
			line += "，发的时候不扣，有人领才从你的 Credit 商户付；余额 hb 查不到"
		} else {
			line += "，发的时候不扣，有人领才从你在那个网站的账号付"
		}
		fmt.Fprintln(out, line)
	}
	if open > 0 {
		fmt.Fprintf(out, "其中 %d 个没有口令，拿到链接就能领\n", open)
	}
}

// runDrip sends what is left, and says how to go on when it stops.
func (b *sendBatch) runDrip(cmd *cobra.Command, a dripSender, bodies map[int]map[string]any, interval time.Duration) error {
	out, news := cmd.OutOrStdout(), cmd.OutOrStdout()
	if flagJSON {
		news = cmd.ErrOrStderr()
	}
	if err := b.save(); err != nil {
		return err
	}
	err := b.sendDrips(cmd.Context(), a, bodies, interval, news)
	if flagJSON {
		if perr := printJSON(out, b.resultJSON()); err == nil {
			err = perr
		}
	} else {
		fmt.Fprintf(out, "批次 %s：%s\n", b.ID, b.summary())
		if err == nil && b.count(sendOpen) > 0 {
			fmt.Fprintf(cmd.ErrOrStderr(), "分享：hb drip send export %s --copy（格式看 --help）\n", b.ID)
		}
	}
	if b.count(sendPlanned, sendOpening) > 0 {
		fmt.Fprintf(cmd.ErrOrStderr(), "接着发：hb drip send resume %s\n", b.ID)
	}
	if n := b.count(sendFailed); err == nil && n > 0 {
		err = fmt.Errorf("有 %d 个 Drip 没收，改好以后另外发", n)
	}
	return err
}

// dripInDoubt: the packet may have been sent. A refusal in the site's own
// words, or being told to slow down, says that it was not.
func dripInDoubt(err error) bool {
	var limited *httpx.RateLimitedError
	if err == nil || errors.As(err, &limited) {
		return false
	}
	var ae *drip.APIError
	return !(errors.As(err, &ae) && ae.Code != "" && (ae.Status < 500 || ae.Code == "points_down"))
}

// dripLooked are the refusals the site gives only after it looked for an
// earlier packet of the same request: there is none. After the others, one
// that was in doubt still is.
var dripLooked = []string{"balance", "held", "frozen", "limit", "banned", "no_merchant", "link"}

// sendDrips sends the packets one by one. One the site will not have is
// marked and the rest go on; anything else would stop the next one too.
func (b *sendBatch) sendDrips(ctx context.Context, a dripSender, bodies map[int]map[string]any, wait time.Duration, out io.Writer) error {
	first := true
	for i := range b.Rows {
		r := &b.Rows[i]
		if r.State != sendPlanned && r.State != sendOpening {
			continue
		}
		if !first {
			if err := pause(ctx, wait); err != nil {
				return err
			}
		}
		first = false
		doubt := r.State == sendOpening
		r.State, r.OpenedAt = sendOpening, time.Now()
		if err := b.save(); err != nil {
			return err
		}
		var code string
		var err error
		for try := 0; ; try++ {
			if code, err = a.d.Send(ctx, a.s, r.RequestID, bodies[i]); !dripInDoubt(err) {
				break
			}
			doubt = true
			if try == 2 || pause(ctx, dripAgain) != nil {
				break
			}
		}
		if err == nil {
			r.State, r.ID, r.Problem = sendOpen, code, ""
			if err := b.save(); err != nil {
				return err
			}
			fmt.Fprintf(out, "✓ %s  %s\n", oneLine(r.Title), b.link(code))
			continue
		}
		var ae *drip.APIError
		errors.As(err, &ae)
		// of points the balance is asked first
		if ae != nil && slices.Contains(dripLooked, ae.Code) && (ae.Code != "balance" || r.Currency == packet.Drip || r.Currency == "ldc") {
			doubt = false
		}
		r.Problem = oneLine(strings.TrimPrefix(err.Error(), "drip: "))
		theirs := !doubt && ae != nil && slices.Contains([]string{"bad_input", "check_off", "link", "not_yours", "step"}, ae.Code)
		switch {
		case theirs:
			r.State, r.OpenedAt = sendFailed, time.Time{}
		case !doubt:
			r.State, r.OpenedAt = sendPlanned, time.Time{}
		}
		if serr := b.save(); serr != nil {
			return serr
		}
		switch {
		case theirs:
			fmt.Fprintf(out, "  第 %d 行「%s」Drip 不收：%s\n", r.Line, oneLine(r.Title), r.Problem)
		case doubt:
			return fmt.Errorf("「%s」不知道发了没有：%s", oneLine(r.Title), r.Problem)
		default:
			return fmt.Errorf("「%s」没发出去：%s", oneLine(r.Title), r.Problem)
		}
	}
	return nil
}

func newDripResumeCmd() *cobra.Command {
	var o sendOptions
	cmd := &cobra.Command{
		Use:   "resume <批次号>",
		Short: "接着发没发完的一批",
		Long: "接着发没发完的一批。已经发了的不会再发；不知道发了没有的，用原来的单号再问一次，发过就不会再发。\n" +
			"hb 要重新读一遍原来的文件，所以要带上当时的 --template、--set 等选项。内容和当时不一样就不发。",
		Example: "  hb drip send resume 261225-1a2b3c\n  hb drip send resume 261225-1a2b3c --template 晚安.toml",
		Args:    cobra.ExactArgs(1),
		RunE:    func(cmd *cobra.Command, args []string) error { return resumeDrip(cmd, args[0], o) },
	}
	f := cmd.Flags()
	dripSettingFlags(f, &o)
	f.BoolVar(&o.yes, "yes", false, "不再询问；要先在 config.toml 里设上限")
	f.DurationVar(&o.interval, "interval", dripPause, dripPauseUsage)
	return cmd
}

func resumeDrip(cmd *cobra.Command, id string, o sendOptions) error {
	origin, err := dripOrigin()
	if err != nil {
		return err
	}
	b, err := loadBatchOf(origin, dripSendCmd, id)
	if err != nil {
		return err
	}
	if !o.yes && (flagJSON || !interactive()) {
		return errors.New("要你确认：在终端里运行，或者加 --yes")
	}
	if o.interval < 0 {
		return errors.New("--interval 不能是负数")
	}
	out := cmd.OutOrStdout()
	if b.count(sendPlanned, sendOpening) == 0 {
		fmt.Fprintln(out, "这一批已经发完了")
		return nil
	}
	a, err := openDripSender(cmd.Context())
	if err != nil {
		return err
	}
	if a.id() != b.AccountID {
		return fmt.Errorf("这一批是 @%s 发的（档案 %s），现在登录的是 @%s，换回那个账号：--profile %s", oneLine(b.Username), b.Profile, oneLine(a.me.User.Username), b.Profile)
	}
	if o.file == "" {
		o.file = b.File
	}
	// as of then: an opening time that has passed since was right
	ps, err := readPackets(o, packet.Values{}, b.Created, packet.BuildDrip)
	if err != nil {
		return err
	}
	if err := a.prepare(cmd.Context(), ps, false); err != nil {
		return err
	}
	bodies := map[int]map[string]any{}
	for i, r := range b.Rows {
		if r.State != sendPlanned && r.State != sendOpening {
			continue
		}
		if len(ps) == len(b.Rows) {
			bodies[i] = a.body(ps[i])
		}
		if packet.Digest(bodies[i]) != r.Digest {
			return fmt.Errorf("「%s」和当时的内容不一样（文件、模板或者选项变了），没法接着发，用当时的内容再试", oneLine(r.Title))
		}
	}
	if err := b.withinLimits(o.yes); err != nil {
		return err
	}
	if err := a.refuses(b); err != nil {
		return err
	}
	if !o.yes {
		showBatch(out, b)
		order, sum := b.totals()
		for _, c := range order {
			fmt.Fprintf(out, "还要发 %s %s\n", sum[c], currencyName(c))
		}
		if err := ask("接着发吗？", "发"); err != nil {
			return err
		}
	}
	return b.runDrip(cmd, a, bodies, o.interval)
}

func newDripExportCmd() *cobra.Command {
	var o exportOptions
	cmd := &cobra.Command{
		Use:   "export <批次号>...",
		Short: "把发出去的红包导出成链接或表格",
		Long: "把一批红包写成能直接贴出去的内容：\n" +
			"  网页（url）  网页链接，一行一个（默认）\n" +
			"  帖子（md）  带标题的链接列表，发到社区用\n" +
			"  表格（csv）  CSV 表格，Excel 能直接打开\n\n" +
			"默认写到屏幕上；--copy 放进剪贴板，--out 写进文件。没发出去的不会导出。\n" +
			"口令不在批次记录里，要的话看你自己的表格。",
		Example: "  hb drip send export 261225-1a2b3c --copy\n  hb drip send export 261225-1a2b3c --as 帖子 --only 1-20",
		Args:    cobra.MinimumNArgs(1),
		RunE:    func(cmd *cobra.Command, args []string) error { return exportDrip(cmd, args, o) },
	}
	f := cmd.Flags()
	f.StringVar(&o.as, "as", "url", "格式：网页 | 帖子 | 表格")
	f.StringVar(&o.only, "only", "", "只要第几个到第几个，比如 1-20")
	f.StringVar(&o.out, "out", "", "写进文件，不覆盖已有的")
	f.BoolVar(&o.copy, "copy", false, "放进剪贴板")
	return cmd
}

// mdText keeps a title from being read as Markdown or HTML.
var mdText = strings.NewReplacer(`\`, `\\`, "[", `\[`, "]", `\]`, "*", `\*`, "_", `\_`, "`", "\\`", "<", "&lt;", "&", "&amp;")

func exportDrip(cmd *cobra.Command, args []string, o exportOptions) error {
	if o.copy && o.out != "" {
		return errors.New("--copy 和 --out 选一个")
	}
	as, ok := map[string]string{"url": "url", "网页": "url", "md": "md", "帖子": "md", "csv": "csv", "表格": "csv"}[o.as]
	if !ok {
		return fmt.Errorf("没有 %q 这种格式，只有 网页、帖子 和 表格", o.as)
	}
	o.as = as
	origin, err := dripOrigin()
	if err != nil {
		return err
	}
	var rows []sendRow
	skipped := 0
	for _, id := range args {
		b, err := loadBatchOf(origin, dripSendCmd, id)
		if err != nil {
			return err
		}
		for _, r := range b.Rows {
			if r.State == sendOpen {
				rows = append(rows, r)
			} else {
				skipped++
			}
		}
	}
	if rows, err = pickOnly(rows, o.only); err != nil {
		return err
	}
	if len(rows) == 0 {
		return errors.New("还没有发出去的红包")
	}
	var text bytes.Buffer
	table := [][]string{{"标题", "总额", "来源", "份数", "链接"}}
	for _, r := range rows {
		switch link := drip.Link(r.ID); o.as {
		case "url":
			fmt.Fprintln(&text, link)
		case "md":
			fmt.Fprintf(&text, "- [%s](%s)\n", mdText.Replace(oneLine(r.Title)), link)
		case "csv":
			table = append(table, []string{oneLine(r.Title), r.Amount.String(), currencyName(r.Currency), strconv.Itoa(r.Count), link})
		}
	}
	if o.as == "csv" {
		text.WriteString("\ufeff") // or Excel reads it as GBK
		if err := csv.NewWriter(&text).WriteAll(table); err != nil {
			return err
		}
	}
	return o.deliver(cmd, text.String(), len(rows), skipped)
}
