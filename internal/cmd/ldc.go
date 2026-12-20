package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/charmbracelet/huh"
	"github.com/mattn/go-runewidth"
	"github.com/spf13/cobra"

	"hb/internal/auth"
	"hb/internal/httpx"
	"hb/internal/ldc"
	"hb/internal/provider/lafish"
	"hb/internal/sixel"
	"hb/internal/store"
	"hb/internal/ui"
)

func newLDCCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "ldc",
		Short: "用自己的集市应用付 LDC",
		Long: "用你在 LINUX DO Credit（credit.linux.do）集市里的应用付 LDC。\n\n" +
			"钱从应用主人的余额里出，拿着 Client ID 和 Secret 就能花光，所以只填你自己的，或者主人同意交给你的应用。\n" +
			"Secret 存在系统钥匙串里。余额、流水、转账和 Credit 自带的红包要网页登录，这里做不了。",
	}
	cmd.AddCommand(newLDCAddCmd(), newLDCImportCmd(), newLDCAppsCmd(), newLDCRemoveCmd(), newLDCPayCmd(), newLDCTransferCmd(), newLDCOrderCmd(), newLDCLinkCmd(), newLDCContactsCmd())
	return cmd
}

func printJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

// ask puts a yes/no question on the terminal; no is the answer it starts on.
func ask(question, yes string) error {
	if !interactive() {
		return errors.New("不是交互终端，没法确认")
	}
	ok := false
	if err := huh.NewConfirm().Title(question).Affirmative(yes).Negative("算了").Value(&ok).Run(); err != nil {
		return err
	}
	if !ok {
		return errors.New("已取消")
	}
	return nil
}

// pickApp is the application to use: the one named, the only one, or asked.
func pickApp(b *ldc.Book, alias string) (ldc.App, error) {
	apps, err := b.Apps()
	if err != nil {
		return ldc.App{}, err
	}
	if len(apps) == 0 {
		return ldc.App{}, errors.New("还没有保存应用：先运行 hb ldc add <别名>")
	}
	if alias == "" && len(apps) == 1 {
		return apps[0], nil
	}
	if alias == "" {
		opts := make([]choice, len(apps))
		for i, a := range apps {
			opts[i] = choice{a.Alias + "（" + a.ClientID + "）", a.Alias}
		}
		if alias, err = selectOne("用哪个应用？", opts); errors.Is(err, ErrNotInteractive) {
			return ldc.App{}, errors.New("有好几个应用，用 --app <别名> 说明用哪个")
		} else if err != nil {
			return ldc.App{}, err
		}
	}
	for _, a := range apps {
		if a.Alias == alias {
			return a, nil
		}
	}
	return ldc.App{}, fmt.Errorf("没有叫「%s」的应用（hb ldc apps 看有哪些）", alias)
}

func appAliasFlag(*cobra.Command, []string, string) ([]cobra.Completion, cobra.ShellCompDirective) {
	var out []cobra.Completion
	if b, err := ldc.Open(); err == nil {
		apps, _ := b.Apps()
		for _, a := range apps {
			out = append(out, a.Alias)
		}
	}
	return out, cobra.ShellCompDirectiveNoFileComp
}

func appAliases(c *cobra.Command, args []string, s string) ([]cobra.Completion, cobra.ShellCompDirective) {
	if len(args) > 0 {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	return appAliasFlag(c, args, s)
}

func newLDCAddCmd() *cobra.Command {
	var clientID, owner, ownerID string
	var stdin bool
	cmd := &cobra.Command{
		Use:   "add <别名>",
		Short: "保存一个集市应用（Client ID 和 Secret）",
		Long: "保存一个集市应用。Client ID 和 Secret 在 credit.linux.do 的集市里，你的应用详情页上。\n" +
			"先向 Credit 核对一次（查一个不存在的单号，不动钱），对了才保存。\n" +
			"别名已经存过同一个应用时，换成新的 Secret。\n\n" +
			"用 --owner 记下应用是谁的，之后 hb ldc transfer 就能转给它。",
		Example: "  hb ldc add shop\n  hb ldc add friend --owner neo\n  hb ldc add shop --client-id <ID> --secret-stdin < secret.txt",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			alias := args[0]
			if !ldc.ValidAlias(alias) {
				return errors.New("别名只能用文字、数字、- 和 _，最多 32 个字")
			}
			b, err := ldc.Open()
			if err != nil {
				return err
			}
			var whose *ldc.Contact
			if owner != "" {
				p, err := appOwner(cmd, b, owner, ownerID)
				if err != nil {
					return err
				}
				whose = &p.Contact
			}
			if clientID == "" {
				if clientID, err = inputText("Client ID", "集市应用详情页上的 Client ID", false); errors.Is(err, ErrNotInteractive) {
					return errors.New("不是交互终端：用 --client-id 和 --secret-stdin")
				} else if err != nil {
					return err
				}
			}
			clientID = strings.TrimSpace(clientID)
			if !ldc.ValidClientID(clientID) {
				return errors.New("Client ID 写得不对")
			}
			var secret string
			if stdin {
				raw, err := io.ReadAll(io.LimitReader(cmd.InOrStdin(), 8<<10))
				if err != nil {
					return err
				}
				secret = string(raw)
			} else if secret, err = inputText("Client Secret", "输入时不显示", true); errors.Is(err, ErrNotInteractive) {
				return errors.New("不是交互终端：用 --secret-stdin 从标准输入给 Secret")
			} else if err != nil {
				return err
			}
			if secret = strings.TrimSpace(secret); secret == "" {
				return errors.New("Secret 是空的")
			}
			if err := checkApp(cmd.Context(), b, clientID, secret); err != nil {
				return fmt.Errorf("没有保存：%w", err)
			}
			if err := b.SaveApp(ldc.App{Alias: alias, ClientID: clientID, Owner: whose}, secret); err != nil {
				return err
			}
			warnPlainSecret(cmd)
			out := cmd.OutOrStdout()
			if flagJSON {
				return printJSON(out, map[string]any{"alias": alias, "client_id": clientID})
			}
			fmt.Fprintf(out, "%s Credit 认这个应用，已保存为 %s\n", ui.For(out).Mark(true), ui.For(out).Accent(alias))
			return nil
		},
	}
	cmd.Flags().StringVar(&clientID, "client-id", "", "应用的 Client ID（默认询问）")
	cmd.Flags().BoolVar(&stdin, "secret-stdin", false, "从标准输入读 Secret，不再询问")
	ownerFlags(cmd, &owner, &ownerID)
	return cmd
}

// warnPlainSecret says so when the last secret saved is not in a keychain.
func warnPlainSecret(cmd *cobra.Command) {
	if auth.LastBackend() != auth.BackendFile {
		return
	}
	path, _ := auth.FallbackPath()
	w := cmd.ErrOrStderr()
	fmt.Fprintln(w, ui.For(w).Warn("没有可用的系统钥匙串，Secret 存进了 "+path+"，没有加密；拿到它就能花你的 LDC。"))
}

func ownerFlags(cmd *cobra.Command, owner, id *string) {
	cmd.Flags().StringVar(owner, "owner", "", "应用主人的 LINUX DO 用户名")
	cmd.Flags().StringVar(id, "owner-id", "", "应用主人的数字 ID（不写就自动查）")
}

// appOwner is the person named as an application's owner.
func appOwner(cmd *cobra.Command, b *ldc.Book, owner, id string) (payee, error) {
	username, err := parseUsername(owner)
	if err != nil {
		return payee{}, err
	}
	return findPayee(cmd, b, username, id)
}

func newLDCAppsCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "apps",
		Short: "列出保存的应用",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			b, err := ldc.Open()
			if err != nil {
				return err
			}
			apps, err := b.Apps()
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if flagJSON {
				return printJSON(out, append([]ldc.App{}, apps...))
			}
			u := ui.For(out)
			if len(apps) == 0 {
				fmt.Fprintln(out, "还没有保存应用：hb ldc add <别名>")
			}
			for _, a := range apps {
				whose := ""
				if a.Owner != nil {
					whose = "  @" + ldc.Clean(a.Owner.Username)
				}
				fmt.Fprintf(out, "%s  %s%s\n", u.Accent(ui.Pad(a.Alias, 16)), u.Dim(a.ClientID), whose)
			}
			return nil
		},
	}
}

func newLDCRemoveCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "remove <别名>",
		Short: "删掉一个应用和它的 Secret",
		Long:  "从这台电脑上删掉一个应用和它的 Secret。付款记录留着；Credit 上的应用不受影响。",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			b, err := ldc.Open()
			if err != nil {
				return err
			}
			if err := b.RemoveApp(args[0]); err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if flagJSON {
				return printJSON(out, map[string]any{"removed": args[0]})
			}
			fmt.Fprintln(out, ui.For(out).Mark(true)+" 已删除 "+args[0])
			return nil
		},
	}
}

// Who is paid

// payee is who a payment goes to, and how hb knows their id.
type payee struct {
	ldc.Contact
	from string // contacts, lafish or typed
}

var payeeFrom = map[string]string{"contacts": "通讯录", "lafish": "lafish 查到", "typed": "你填的", "app": "记下的商户主人"}

var usernameRe = regexp.MustCompile(`^[\p{L}\p{N}][\p{L}\p{N}_.-]{0,59}$`)

func parseUsername(s string) (string, error) {
	s = strings.TrimPrefix(strings.TrimSpace(s), "@")
	if !usernameRe.MatchString(s) {
		return "", fmt.Errorf("%q 不像 LINUX DO 用户名", ldc.Clean(s))
	}
	return s, nil
}

// findPerson asks lafish who a username is; tests replace it.
var findPerson = func(ctx context.Context, username string) (*lafish.Person, error) {
	credit, err := ldc.CurrentSite()
	if err != nil {
		return nil, err
	}
	site, err := lafish.CurrentSite()
	if err != nil {
		return nil, err
	}
	// A test lafish may have made-up people, so it never names who the real
	// Credit pays. The other way round is fine: only the name is looked up.
	if credit.Production() && !site.Production() {
		return nil, errors.New("现在连的是测试 lafish，它查到的人不能用来在线上 Credit 付款")
	}
	prof, err := profileName()
	if err != nil {
		return nil, err
	}
	s, err := loadSession(prof, "lafish")
	if err != nil {
		return nil, errors.New("没有登录 lafish")
	}
	return (&lafish.Lafish{HTTP: httpx.New()}).FindPerson(ctx, s, username)
}

// findPayee works out the numeric id: what was typed, the contacts, lafish,
// then the person at the terminal.
func findPayee(cmd *cobra.Command, b *ldc.Book, username, id string) (payee, error) {
	if id != "" {
		if !ldc.ValidUserID(id) {
			return payee{}, fmt.Errorf("数字 ID %q 写得不对", ldc.Clean(id))
		}
		return payee{Contact: ldc.Contact{UserID: id, Username: username}, from: "typed"}, nil
	}
	c, err := b.FindContact(username)
	if err != nil {
		return payee{}, err
	}
	if c != nil {
		return payee{Contact: *c, from: "contacts"}, nil
	}
	why := "这个人没有登录过 lafish"
	p, err := findPerson(cmd.Context(), username)
	if err != nil {
		why = err.Error()
	} else if p != nil {
		if !strings.EqualFold(p.Username, username) || !ldc.ValidUserID(p.LinuxDoID) {
			return payee{}, errors.New("lafish 回的不是这个人")
		}
		// its spelling of the name: Credit compares the case too
		return payee{Contact: ldc.Contact{UserID: p.LinuxDoID, Username: p.Username, Name: ldc.Clean(p.DisplayName), AvatarURL: p.AvatarURL}, from: "lafish"}, nil
	}
	page := "https://linux.do/u/" + url.PathEscape(username) + ".json"
	if !interactive() || flagJSON {
		return payee{}, fmt.Errorf("查不到 @%s 的数字 ID（%s）。用 --id 填上；可以在浏览器里打开 %s，看 user 里的 id", username, why, page)
	}
	id, err = inputText("@"+username+" 的数字 ID", "没查到（"+why+"）。可以问对方，或在浏览器里打开 "+page+" ，看 user 里的 id", false)
	if err != nil {
		return payee{}, err
	}
	if id = strings.TrimSpace(id); !ldc.ValidUserID(id) {
		return payee{}, errors.New("数字 ID 写得不对")
	}
	return payee{Contact: ldc.Contact{UserID: id, Username: username}, from: "typed"}, nil
}

// avatarHost is the only place a picture is fetched from.
const avatarHost = "cdn.ldstatic.com"

// avatar fetches someone's picture. It is only decoration: any trouble, none.
func avatar(ctx context.Context, address string) image.Image {
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "https" || u.Host != avatarHost {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, err := http.NewRequest(http.MethodGet, u.String(), nil)
	if err != nil {
		return nil
	}
	resp, err := httpx.New().Do(ctx, req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil
	}
	return decodeAvatar(resp.Body)
}

func decodeAvatar(r io.Reader) image.Image {
	raw, err := io.ReadAll(io.LimitReader(r, 1<<20))
	if err != nil {
		return nil
	}
	conf, _, err := image.DecodeConfig(strings.NewReader(string(raw)))
	if err != nil || conf.Width > 1024 || conf.Height > 1024 {
		return nil
	}
	img, _, err := image.Decode(strings.NewReader(string(raw)))
	if err != nil {
		return nil
	}
	return img
}

// showPayee prints who is about to be paid and how much: with their picture
// on a terminal that can draw it, and otherwise in words alone.
func showPayee(cmd *cobra.Command, p payee, app ldc.App, amount ldc.Amount, remark string) {
	out := cmd.OutOrStdout()
	u := ui.For(out)
	who := u.Accent("@" + p.Username)
	if p.Name != "" {
		who = u.Bold(runewidth.Truncate(p.Name, 30, "…")) + "  " + who
	}
	lines := []string{
		who,
		"数字 ID " + p.UserID + u.Dim("（"+payeeFrom[p.from]+"）"),
		"付 " + u.Bold(amount.String()+" LDC") + u.Dim("（用 "+app.Alias+"）"),
		u.Dim("手续费由 Credit 从对方到账里扣"),
	}
	if remark != "" {
		lines = append(lines, "备注："+runewidth.Truncate(remark, 40, "…"))
	}
	if interactive() && p.AvatarURL != "" {
		if t, ok := sixel.Detect(400 * time.Millisecond); ok {
			if img := avatar(cmd.Context(), p.AvatarURL); img != nil {
				fmt.Fprint(out, "\n"+sixel.Beside(img, t, 5, lines)+"\n")
				return
			}
		}
	}
	fmt.Fprintln(out, "\n"+strings.Join(lines, "\n")+"\n")
}

// checkLimits holds a payment to config.toml's [limits].
func checkLimits(b *ldc.Book, amount ldc.Amount, yes bool) error {
	c, err := store.Load()
	if err != nil {
		return err
	}
	minor := func(v float64) ldc.Amount { return ldc.Amount(v*100 + 0.5) }
	if c.Limits.PerCommand < 0 || c.Limits.Daily < 0 {
		return errors.New("config.toml 的 [limits] 不能是负数")
	}
	if yes && c.Limits.PerCommand == 0 {
		return errors.New("--yes 不会再问你，所以要先在 config.toml 里设单笔上限：\n[limits]\nper_command = 10\ndaily = 50")
	}
	if l := minor(c.Limits.PerCommand); l > 0 && amount > l {
		return fmt.Errorf("超过了你设的单笔上限 %s LDC（config.toml 的 limits.per_command）", l)
	}
	if l := minor(c.Limits.Daily); l > 0 {
		sent, err := b.SentOn(time.Now())
		if err != nil {
			return err
		}
		if sent+amount > l {
			return fmt.Errorf("超过了你设的每日上限 %s LDC，今天已经付了 %s（config.toml 的 limits.daily）", l, sent)
		}
	}
	return nil
}

func newLDCPayCmd() *cobra.Command {
	var alias, id, remark string
	var yes bool
	cmd := &cobra.Command{
		Use:   "pay <用户名> <数量>",
		Short: "付 LDC 给一个人",
		Long: "从应用主人的余额付 LDC 给一个人。对方要登录过 Credit。\n\n" +
			"Credit 要用户名和数字 ID 都对得上才付。hb 依次从通讯录、lafish（要登录，对方登录过 lafish 才查得到）找数字 ID，\n" +
			"都没有就问你。付成功以后记进通讯录。\n" +
			"名字和存过的应用一样时不会付，免得付错人；真要付给这个人就写 @用户名。\n\n" +
			"每笔只发一次。结果不明时（比如断网）会拿单号去查，不会换个单号重付；还查不清就用 hb ldc order <单号> 接着处理。",
		Example: "  hb ldc pay neo 10\n  hb ldc pay neo 0.5 --app shop --remark 奶茶",
		Args:    cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			username, err := parseUsername(args[0])
			if err != nil {
				return err
			}
			amount, err := ldc.ParseAmount(args[1])
			if err != nil {
				return err
			}
			if remark, err = parseRemark(remark); err != nil {
				return err
			}
			if !yes && (flagJSON || !interactive()) {
				return errors.New("付款要你确认：在终端里运行，或者加 --yes")
			}
			b, err := ldc.Open()
			if err != nil {
				return err
			}
			if err := checkLimits(b, amount, yes); err != nil {
				return err
			}
			if err := notAnApp(b, args[0]); err != nil {
				return err
			}
			app, err := pickApp(b, alias)
			if err != nil {
				return err
			}
			to, err := findPayee(cmd, b, username, id)
			if err != nil {
				return err
			}
			return pay(cmd, b, app, to, amount, remark, yes)
		},
	}
	f := cmd.Flags()
	f.StringVar(&alias, "app", "", "用哪个应用（只存了一个时不用写）")
	f.StringVar(&id, "id", "", "对方的 LINUX DO 数字 ID（不写就自动查）")
	f.StringVar(&remark, "remark", "", "备注，最多 100 个字")
	f.BoolVar(&yes, "yes", false, "不再询问，直接付（要先在 config.toml 设单笔上限）")
	return cmd
}

// notAnApp stops a payment to a person who only happens to be named like a
// saved application, which is probably what was meant. "@name" is the person.
func notAnApp(b *ldc.Book, typed string) error {
	if strings.HasPrefix(strings.TrimSpace(typed), "@") {
		return nil
	}
	apps, err := b.Apps()
	if err != nil {
		return err
	}
	for _, a := range apps {
		if strings.EqualFold(a.Alias, strings.TrimSpace(typed)) {
			return fmt.Errorf("「%s」是你存的应用，pay 只付给人。转给这个应用用 hb ldc transfer <从哪个应用> %s <数量>；真要付给叫这个名字的人，写成 @%s", a.Alias, a.Alias, a.Alias)
		}
	}
	return nil
}

// pay makes one payment: shown, confirmed unless yes, sent once, reported.
func pay(cmd *cobra.Command, b *ldc.Book, app ldc.App, to payee, amount ldc.Amount, remark string, yes bool) error {
	client, err := b.Client(app)
	if err != nil {
		return err
	}
	if old, err := b.InDoubt(app.ClientID, to.UserID, amount); err != nil {
		return err
	} else if old != nil {
		return settleFirst(cmd.Context(), b, client, *old)
	}
	if !flagJSON {
		showPayee(cmd, to, app, amount, remark)
	}
	if !yes {
		if err := ask(fmt.Sprintf("付 %s LDC 给 @%s？", amount, to.Username), "付款"); err != nil {
			return err
		}
	}
	r, err := b.Send(cmd.Context(), client, ldc.Record{
		No: ldc.NewNo(), ClientID: app.ClientID, UserID: to.UserID, Username: to.Username, Amount: amount, Remark: remark,
	}, false)
	if err != nil {
		return err
	}
	return report(cmd, b, r, &to)
}

func newLDCTransferCmd() *cobra.Command {
	var owner, ownerID, remark string
	var yes bool
	cmd := &cobra.Command{
		Use:   "transfer <从哪个应用> <到哪个应用> <数量>",
		Short: "在两个人的应用之间转 LDC",
		Long: "从一个应用转 LDC 到另一个应用，两个都要先用 hb ldc add 存好。反过来写就是转回去。\n\n" +
			"应用没有自己的余额：钱从前一个应用的主人账户里出，进后一个应用的主人账户。\n" +
			"所以两个应用要属于不同的人，同一个人的转不了（Credit 不让付给自己）。\n\n" +
			"Credit 查不到应用是谁的，第一次转给它时 hb 会问你，付成功后记住；也可以用 --owner 写明。\n" +
			"确认之前看清楚收款人，填错了钱就给了别人。Credit 会从对方到账里扣分发费，费率看前一个应用主人的等级。",
		Example: "  hb ldc transfer mine friend 10\n  hb ldc transfer mine friend 10 --owner neo",
		Args:    cobra.ExactArgs(3),
		RunE: func(cmd *cobra.Command, args []string) error {
			amount, err := ldc.ParseAmount(args[2])
			if err != nil {
				return err
			}
			if remark, err = parseRemark(remark); err != nil {
				return err
			}
			if !ldc.ValidAlias(args[0]) || !ldc.ValidAlias(args[1]) {
				return errors.New("应用写它的别名（hb ldc apps 看有哪些）")
			}
			if args[0] == args[1] {
				return errors.New("两个是同一个应用")
			}
			if !yes && (flagJSON || !interactive()) {
				return errors.New("付款要你确认：在终端里运行，或者加 --yes")
			}
			b, err := ldc.Open()
			if err != nil {
				return err
			}
			if err := checkLimits(b, amount, yes); err != nil {
				return err
			}
			from, err := pickApp(b, args[0])
			if err != nil {
				return err
			}
			into, err := pickApp(b, args[1])
			if err != nil {
				return err
			}
			var to payee
			if owner == "" && ownerID == "" && into.Owner != nil {
				to = payee{Contact: *into.Owner, from: "app"}
			} else {
				if owner == "" {
					if owner, err = inputText("「"+into.Alias+"」是谁的应用？", "主人的 LINUX DO 用户名，钱会付给这个人", false); errors.Is(err, ErrNotInteractive) {
						return fmt.Errorf("还不知道「%s」是谁的，用 --owner <用户名> 写明", into.Alias)
					} else if err != nil {
						return err
					}
				}
				if to, err = appOwner(cmd, b, owner, ownerID); err != nil {
					return err
				}
			}
			if from.Owner != nil && from.Owner.UserID == to.UserID {
				return fmt.Errorf("两个应用都是 @%s 的，花的是同一份余额，不用转（Credit 也不让付给自己）", ldc.Clean(to.Username))
			}
			if err := pay(cmd, b, from, to, amount, remark, yes); err != nil {
				return err
			}
			if into.Owner == nil || into.Owner.UserID != to.UserID {
				if err := b.SetOwner(into.Alias, to.Contact); err != nil {
					fmt.Fprintln(cmd.ErrOrStderr(), "没能记下应用的主人："+err.Error())
				}
			}
			return nil
		},
	}
	ownerFlags(cmd, &owner, &ownerID)
	f := cmd.Flags()
	f.Lookup("owner").Usage = "后一个应用的主人（LINUX DO 用户名），钱付给这个人"
	f.StringVar(&remark, "remark", "", "备注，最多 100 个字")
	f.BoolVar(&yes, "yes", false, "不再询问，直接付（要先在 config.toml 设单笔上限）")
	return cmd
}

func parseRemark(s string) (string, error) {
	s = strings.TrimSpace(s)
	if len([]rune(s)) > 100 || ldc.Clean(s) != s {
		return "", errors.New("备注最多 100 个字，不能换行")
	}
	return s, nil
}

// settleFirst deals with an earlier payment in doubt, instead of making the
// same one again.
func settleFirst(ctx context.Context, b *ldc.Book, c *ldc.Client, old ldc.Record) error {
	r, err := b.Refresh(ctx, c, old)
	if err != nil {
		return fmt.Errorf("之前有一笔一样的付款结果不明（单号 %s），先弄清它：%w", old.No, err)
	}
	when := r.CreatedAt.Local().Format("01-02 15:04")
	switch r.State {
	case ldc.StatePaid:
		return fmt.Errorf("%s 那笔一样的付款，刚查到其实已经付成功了（单号 %s），所以这次没有付。真要再付一笔，再运行一次", when, r.No)
	case ldc.StateUnknown:
		return fmt.Errorf("%s 有一笔一样的付款结果不明（单号 %s），再付可能付两次。用 hb ldc order %s --resend 拿原单号重发，Credit 只会付一次", when, r.No, r.No)
	}
	return fmt.Errorf("%s 那笔一样的付款（单号 %s）：%s。这次没有付，要付就再运行一次", when, r.No, r.Message)
}

// report says what became of a payment; only a paid one is no error.
func report(cmd *cobra.Command, b *ldc.Book, r ldc.Record, to *payee) error {
	out := cmd.OutOrStdout()
	if r.State == ldc.StatePaid && to != nil && to.from != "contacts" {
		// Credit matched the name with the id, so this contact is right.
		c := to.Contact
		c.SavedAt = time.Now()
		if err := b.SaveContact(c); err != nil {
			fmt.Fprintln(cmd.ErrOrStderr(), "没能记进通讯录："+err.Error())
		}
	}
	if flagJSON {
		if err := printJSON(out, recordJSON(r)); err != nil {
			return err
		}
	}
	switch r.State {
	case ldc.StatePaid:
		if !flagJSON {
			u := ui.For(out)
			fmt.Fprintf(out, "%s 已付 %s LDC 给 @%s\n", u.Mark(true), r.Amount, r.Username)
			fmt.Fprintln(out, u.Dim("  单号 "+r.No+" · Credit 订单 "+r.TradeNo+" · 到账由 Credit 稍后处理"))
		}
		return nil
	case ldc.StateRefused:
		return fmt.Errorf("没有付：%s", r.Message)
	case ldc.StateNotPaid:
		return fmt.Errorf("%s（单号 %s）", r.Message, r.No)
	}
	return fmt.Errorf("这笔结果不明：%s\n钱可能已经付出去了，先别重新付。单号 %s\n  查结果    hb ldc order %s\n  还是没有  hb ldc order %s --resend（原单号重发，Credit 只会付一次）", r.Message, r.No, r.No, r.No)
}

func recordJSON(r ldc.Record) map[string]any {
	return map[string]any{
		"out_trade_no": r.No, "client_id": r.ClientID, "user_id": r.UserID, "username": r.Username,
		"amount": r.Amount.String(), "remark": r.Remark, "state": r.State, "trade_no": r.TradeNo,
		"message": r.Message, "created_at": r.CreatedAt, "updated_at": r.UpdatedAt,
	}
}

var stateText = map[ldc.State]string{
	ldc.StatePaid: "已付", ldc.StateRefused: "没付", ldc.StateNotPaid: "非成功", ldc.StateUnknown: "不明",
}

func newLDCOrderCmd() *cobra.Command {
	var alias string
	var resend, yes bool
	var limit int
	cmd := &cobra.Command{
		Use:   "order [单号]",
		Short: "看付过的单，或查一笔的结果",
		Long: "不带单号：列出这台电脑付过的单（不联网）。带单号：向 Credit 查这一笔现在怎样。\n\n" +
			"--resend 把结果不明的一笔用原单号再发一次。同一个单号 Credit 只收一次，所以不会付两次。",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			b, err := ldc.Open()
			if err != nil {
				return err
			}
			if len(args) == 0 {
				if resend {
					return errors.New("--resend 要写明单号")
				}
				return listOrders(cmd, b, limit)
			}
			r, err := b.Record(args[0])
			if err != nil {
				return err
			}
			if r == nil {
				if resend {
					return errors.New("这台电脑没有这笔的记录，不能重发")
				}
				return queryOther(cmd, b, alias, args[0])
			}
			apps, err := b.Apps()
			if err != nil {
				return err
			}
			var app *ldc.App
			for _, a := range apps {
				if a.ClientID == r.ClientID {
					app = &a
				}
			}
			if app == nil {
				return fmt.Errorf("付这笔的应用（%s）已经删掉了，用 hb ldc add 加回来才能查", r.ClientID)
			}
			client, err := b.Client(*app)
			if err != nil {
				return err
			}
			got, err := b.Refresh(cmd.Context(), client, *r)
			if err != nil {
				return err
			}
			if resend {
				if got.State != ldc.StateUnknown {
					return fmt.Errorf("只有结果不明的才重发，这笔现在是「%s」", stateText[got.State])
				}
				to := payee{Contact: ldc.Contact{UserID: got.UserID, Username: got.Username}, from: "typed"}
				if c, err := b.FindContact(got.Username); err == nil && c != nil && c.UserID == got.UserID {
					to = payee{Contact: *c, from: "contacts"}
				}
				if yes {
					// its limits were checked, and its amount counted, when it was made
					if err := checkLimits(b, 0, true); err != nil {
						return err
					}
				} else {
					if flagJSON || !interactive() {
						return errors.New("重发要你确认：在终端里运行，或者加 --yes")
					}
					showPayee(cmd, to, *app, got.Amount, got.Remark)
					if err := ask("用原单号 "+got.No+" 再发一次？", "重发"); err != nil {
						return err
					}
				}
				if got, err = b.Send(cmd.Context(), client, got, true); err != nil {
					return err
				}
				return report(cmd, b, got, &to)
			}
			return report(cmd, b, got, nil)
		},
	}
	f := cmd.Flags()
	f.StringVar(&alias, "app", "", "查不是这台电脑付的单时，用哪个应用")
	f.BoolVar(&resend, "resend", false, "结果不明的一笔，用原单号再发一次（不会付两次）")
	f.BoolVar(&yes, "yes", false, "重发时不再询问（要先在 config.toml 设单笔上限）")
	f.IntVar(&limit, "limit", 20, "最多列几笔（0 表示全部）")
	return cmd
}

func listOrders(cmd *cobra.Command, b *ldc.Book, limit int) error {
	rs, err := b.Records()
	if err != nil {
		return err
	}
	if limit > 0 && len(rs) > limit {
		rs = rs[:limit]
	}
	out := cmd.OutOrStdout()
	if flagJSON {
		items := make([]map[string]any, len(rs))
		for i, r := range rs {
			items[i] = recordJSON(r)
		}
		return printJSON(out, items)
	}
	if len(rs) == 0 {
		fmt.Fprintln(out, "这台电脑还没有付过")
	}
	u := ui.For(out)
	for _, r := range rs {
		st := ui.Pad(stateText[r.State], 6)
		switch r.State {
		case ldc.StatePaid:
			st = u.Good(st)
		case ldc.StateRefused:
			st = u.Dim(st)
		default:
			st = u.Warn(st)
		}
		fmt.Fprintf(out, "%s  %s  %10s LDC  %s  %s\n", r.CreatedAt.Local().Format("2006-01-02 15:04"), st, r.Amount, ui.Pad("@"+r.Username, 20), u.Dim(r.No))
	}
	return nil
}

// queryOther looks up an order this computer did not make.
func queryOther(cmd *cobra.Command, b *ldc.Book, alias, no string) error {
	app, err := pickApp(b, alias)
	if err != nil {
		return err
	}
	client, err := b.Client(app)
	if err != nil {
		return err
	}
	res := client.Query(cmd.Context(), no)
	if res.Kind != ldc.KindPaid && res.Kind != ldc.KindNotPaid {
		return errors.New(res.Message)
	}
	out := cmd.OutOrStdout()
	if flagJSON {
		return printJSON(out, map[string]any{"out_trade_no": no, "client_id": app.ClientID, "trade_no": res.TradeNo, "amount": res.Amount.String(), "state": res.Kind, "message": res.Message})
	}
	u := ui.For(out)
	fmt.Fprintf(out, "%s %s LDC · Credit 订单 %s\n", u.Mark(res.Kind == ldc.KindPaid), res.Amount, res.TradeNo)
	if res.Message != "" {
		fmt.Fprintln(out, "  "+res.Message)
	}
	return nil
}

// linkSession is lafish with the account to link to; tests replace it.
var linkSession = func() (*lafish.Lafish, auth.Session, error) {
	prof, err := profileName()
	if err != nil {
		return nil, auth.Session{}, err
	}
	s, err := loadSession(prof, "lafish")
	return &lafish.Lafish{HTTP: httpx.New()}, s, err
}

func newLDCLinkCmd() *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "link [别名]",
		Short: "把应用填进 lafish 的商户配置",
		Long: "把应用的 Client ID 和 Secret 填进 lafish（hb.lafi.sh）的商户配置，之后在网页上发 LDC 红包就从它付。\n\n" +
			"要用 cookie 登录 lafish，个人令牌做不了。这会把 Secret 交给 lafish 保存。\n" +
			"一个 Client ID 在 lafish 只归第一个填它的账号，以后换不了账号，所以先看清登录的是谁。",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			alias := ""
			if len(args) == 1 {
				alias = args[0]
			}
			b, err := ldc.Open()
			if err != nil {
				return err
			}
			site, err := lafish.CurrentSite()
			if err != nil {
				return err
			}
			if site.Production() != b.Site.Production() {
				return fmt.Errorf("lafish 是 %s，Credit 是 %s，一个线上一个测试，不能把 Secret 填过去", site.Origin, b.Site.Origin)
			}
			app, err := pickApp(b, alias)
			if err != nil {
				return err
			}
			lf, s, err := linkSession()
			if err != nil {
				return err
			}
			if s.Token != "" {
				return errors.New("lafish 现在是用个人令牌登录的，令牌不能改商户配置；先 hb login lafish --method ext（或 paste、clean）换成 cookie 登录")
			}
			ctx := cmd.Context()
			me, err := lf.GetViewer(ctx, s)
			if err != nil {
				return err
			}
			now, err := lf.CurrentMerchant(ctx, s)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			u := ui.For(out)
			if now != nil {
				if now.ClientID == app.ClientID {
					if flagJSON {
						return printJSON(out, map[string]any{"merchant_id": now.ID, "client_id": app.ClientID, "username": me.Username, "verification": now.CredentialVerification.Status, "already_linked": true})
					}
					fmt.Fprintf(out, "%s @%s 的商户已经是这个应用了\n", u.Mark(true), me.Username)
					return nil
				}
				return fmt.Errorf("@%s 在 lafish 已经有商户「%s」，一个账号只能有一个；要换请在网页上改：%s/me", me.Username, ldc.Clean(now.Label), site.Origin)
			}
			if !yes {
				if flagJSON || !interactive() {
					return errors.New("要你确认：在终端里运行，或者加 --yes")
				}
				fmt.Fprintf(out, "\n把 %s（%s）的 Client ID 和 Secret 交给 %s\n登录的账号：%s\n%s\n\n", u.Accent(app.Alias), app.ClientID, site.Origin, u.Accent("@"+me.Username),
					u.Warn("填了以后，这个 Client ID 在 lafish 一直归这个账号。"))
				if err := ask("填进 @"+me.Username+" 的商户配置？", "填进去"); err != nil {
					return err
				}
			}
			client, err := b.Client(app)
			if err != nil {
				return err
			}
			m, err := lf.AddMerchant(ctx, s, app.Alias, app.ClientID, client.Secret)
			if err != nil {
				return err
			}
			if flagJSON {
				return printJSON(out, map[string]any{"merchant_id": m.ID, "client_id": app.ClientID, "username": me.Username, "verification": m.CredentialVerification.Status, "already_linked": false})
			}
			fmt.Fprintf(out, "%s 已填进 @%s 的商户配置\n", u.Mark(true), me.Username)
			if m.CredentialVerification.Status != "passed" {
				fmt.Fprintln(out, u.Dim("  lafish 还在核对，结果看 "+site.Origin+"/me"))
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&yes, "yes", false, "不再询问，直接填")
	return cmd
}

func newLDCContactsCmd() *cobra.Command {
	var add, remove string
	cmd := &cobra.Command{
		Use:   "contacts",
		Short: "通讯录：用户名和数字 ID",
		Long:  "列出、添加或删除通讯录里的人。付成功过的会自动记进来。",
		Example: "  hb ldc contacts\n  hb ldc contacts --add neo=1\n" +
			"  hb ldc contacts --remove neo",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			b, err := ldc.Open()
			if err != nil {
				return err
			}
			if add != "" && remove != "" {
				return errors.New("--add 和 --remove 一次只能用一个")
			}
			if add != "" {
				name, id, ok := strings.Cut(add, "=")
				username, err := parseUsername(name)
				if err != nil {
					return err
				}
				if !ok || !ldc.ValidUserID(id) {
					return errors.New("写成 --add 用户名=数字ID")
				}
				if err := b.SaveContact(ldc.Contact{UserID: id, Username: username, SavedAt: time.Now()}); err != nil {
					return err
				}
			}
			if remove != "" {
				if err := b.RemoveContact(strings.TrimPrefix(remove, "@")); err != nil {
					return err
				}
			}
			cs, err := b.Contacts()
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if flagJSON {
				return printJSON(out, append([]ldc.Contact{}, cs...))
			}
			u := ui.For(out)
			if len(cs) == 0 {
				fmt.Fprintln(out, "通讯录是空的")
			}
			for _, c := range cs {
				fmt.Fprintf(out, "%s  %s  %s\n", u.Accent(ui.Pad("@"+c.Username, 24)), ui.Pad(c.UserID, 10), runewidth.Truncate(c.Name, 30, "…"))
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&add, "add", "", "添加一个人：用户名=数字ID")
	cmd.Flags().StringVar(&remove, "remove", "", "删掉一个人：用户名")
	return cmd
}
