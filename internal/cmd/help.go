package cmd

import (
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"hb/internal/ui"
)

// The help screens: grouped, one line per command, headings and the names of
// commands in colour where the terminal has it (plain text in a pipe).

// usageTemplate is cobra's, in Chinese, with headings and command names styled.
const usageTemplate = `{{h "用法"}}{{if .Runnable}}
  {{useLine .}}{{end}}{{if .HasAvailableSubCommands}}
  {{.CommandPath}} <命令> [选项]{{end}}{{if gt (len .Aliases) 0}}

{{h "别名"}}
  {{.NameAndAliases}}{{end}}{{if .HasExample}}

{{h "示例"}}
{{.Example}}{{end}}{{if .HasAvailableSubCommands}}{{$cmds := .Commands}}{{if eq (len .Groups) 0}}

{{h "命令"}}{{range $cmds}}{{if (or .IsAvailableCommand (eq .Name "help"))}}
  {{name (rpad .Name .NamePadding)}} {{.Short}}{{end}}{{end}}{{else}}{{range $group := .Groups}}

{{h .Title}}{{range $cmds}}{{if (and (eq .GroupID $group.ID) (or .IsAvailableCommand (eq .Name "help")))}}
  {{name (rpad .Name .NamePadding)}} {{.Short}}{{end}}{{end}}{{end}}{{if not .AllChildCommandsHaveGroup}}

{{h "其他"}}{{range $cmds}}{{if (and (eq .GroupID "") (or .IsAvailableCommand (eq .Name "help")))}}
  {{name (rpad .Name .NamePadding)}} {{.Short}}{{end}}{{end}}{{end}}{{end}}{{end}}{{if .HasAvailableLocalFlags}}

{{h "选项"}}
{{.LocalFlags.FlagUsages | trimTrailingWhitespaces}}{{end}}{{if .HasAvailableInheritedFlags}}

{{h "全局选项"}}
{{.InheritedFlags.FlagUsages | trimTrailingWhitespaces}}{{end}}{{if .HasAvailableSubCommands}}

{{dim (printf "用 \"%s <命令> --help\" 看某个命令的详细说明" .CommandPath)}}{{end}}
`

func init() {
	// Help goes to the terminal's stdout; its colours follow that.
	u := ui.For(os.Stdout)
	cobra.AddTemplateFunc("h", u.Section)
	cobra.AddTemplateFunc("name", u.Accent)
	cobra.AddTemplateFunc("dim", u.Dim)
	cobra.AddTemplateFunc("useLine", func(c *cobra.Command) string {
		return strings.ReplaceAll(c.UseLine(), "[flags]", "[选项]")
	})
}

// flagUsage is each option's description, by name: the same option means the
// same wherever it is used.
var flagUsage = map[string]string{
	"help":            "显示帮助",
	"version":         "显示版本",
	"json":            "输出 JSON（键名始终是英文，不含密钥）",
	"profile":         "账号档案名（默认用配置里的 default_profile）",
	"method":          "登录方式：token | ext | paste | clean（默认询问）；clone 已弃用（新版 Chrome/Edge 读不到）",
	"from-profile":    "clone：要复制的浏览器 profile 目录名（默认 Default）；只写 --from-profile 不带值，会列出这个浏览器的 profile 让你选",
	"keep-clone":      "clone：用完保留复制出的 profile（默认删除）",
	"timeout":         "等你完成登录的最长时间",
	"token-stdin":     "有个人令牌的站点（lafish、unsnow、drip）：从标准输入读令牌，不再询问",
	"download-ext":    "ext：重新下载 hb 固定版本的浏览器扩展（默认已经解压过就直接用）",
	"ext-zip":         "ext：你自己下载的扩展 zip，hb 核对 SHA-256 后帮你解压",
	"mode":            "玩法：auto | tui | cli | text | web",
	"input":           "文字模式：向红包的判定器提交这一条内容（一次）",
	"site":            "矿洞夺宝的游戏站地址（默认取自红包附带的网页）",
	"cli":             "安静的一行一个命令模式，不进全屏",
	"exec":            "执行这些命令（用 ; 分隔）后退出，比如 -x \"d 3 4\"",
	"auto-claim":      "机会用完或收尾开始时，自动领取已经挖到的（只领取，从不替你挖）",
	"no-mouse":        "不接管鼠标（这样终端可以照常选中文字；不加这个时按住 Shift 再选）",
	"render":          "图标模式：auto | glyph | sprite（像素图标要真彩色终端，字体调小图标更大，按 z 切换）",
	"interval":        "轮询广场的间隔（最小 4s，默认 10s）",
	"no-claim":        "只盯广场提醒新红包，不自动领取或报名",
	"no-register":     "不自动报名限时开奖红包（只领直接开抢的红包）",
	"no-upcoming":     "不检查即将开放的定时红包",
	"once":            "只检查一轮当前广场就退出",
	"notify":          "系统通知（hb notify 加过的手机推送也发）：off 不弹 | manual 只弹要你自己动手的（只写 --notify 就是它）| all 领到和报上名的也弹",
	"no-descriptions": "补全时不带说明",
}

// shorts is each command's one line, by full path. Longer explanations are in
// the command's own Long.
var shorts = map[string]string{
	"hb assets":          "管理 Minecraft 原版图标（现场下载，不随 hb 分发）",
	"hb assets fetch":    "下载并核对图标（约 28 MB，一次性）",
	"hb assets check":    "核对已有的图标",
	"hb assets clean":    "删除已下载的图标",
	"hb kddb":            "在终端里玩矿洞夺宝",
	"hb play":            "玩一个 lafish 红包（矿洞夺宝进终端游戏）",
	"hb claim":           "领一个 lafish 红包（直接领取，或在红包页兑换口令）",
	"hb redeem":          "首页口令兑换：先查匹配到哪些红包，确认后领一个",
	"hb watch":           "盯 lafish 红包广场，自动领取与定时报名",
	"hb notify":          "把 hb watch 的通知推到手机（ntfy、Bark）",
	"hb notify add":      "加一个推送，已有的换成新的",
	"hb notify list":     "列出加过的推送",
	"hb notify remove":   "删掉一个推送和它的地址",
	"hb notify test":     "每个通知渠道各发一条测试",
	"hb login":           "登录某个站点并保存会话",
	"hb square":          "看一眼 lafish 红包广场",
	"hb send":            "在 lafish 发红包，一个或者从文件批量发",
	"hb send fields":     "发红包的全部参数和能填什么",
	"hb send status":     "看发到哪了；不写批次号就列出最近的",
	"hb send resume":     "接着发没发完的一批",
	"hb send export":     "把红包导出成链接、小程序、实况图或表格",
	"hb sent":            "我在 lafish 发出的红包",
	"hb received":        "我在 lafish 领到和报名的红包",
	"hb balance":         "我在 lafish 的🐟额",
	"hb withdraw":        "把自己在 lafish 的🐟额转到自己的 LDC 钱包",
	"hb judge":           "在本地写 lafish 代码判定器",
	"hb ldc":             "用自己的集市应用付 LDC",
	"hb ldc add":         "保存一个集市应用（Client ID 和 Secret）",
	"hb ldc import":      "从文件一次保存好几个应用",
	"hb ldc apps":        "列出保存的应用",
	"hb ldc remove":      "删掉一个应用和它的 Secret",
	"hb ldc pay":         "付 LDC 给一个人",
	"hb ldc transfer":    "在两个人的应用之间转 LDC",
	"hb ldc order":       "看付过的单，或查一笔的结果",
	"hb ldc link":        "把应用填进 lafish 的商户配置",
	"hb ldc contacts":    "通讯录：用户名和数字 ID",
	"hb unsnow":          "Unsnow 红包（官方只读接口）",
	"hb mcp":             "给 AI 助手用的 MCP 服务",
	"hb unsnow check":    "查一个红包现在能不能领（不会领取）",
	"hb unsnow plaza":    "看公开红包广场",
	"hb unsnow me":       "令牌属于谁，口令查错次数和验证状态",
	"hb unsnow sent":     "我发出的红包",
	"hb unsnow received": "我已到账的红包",
	"hb zyese":           "打飞机打字游戏（Luminet OpenAPI）",
	"hb zyese login":     "在浏览器里登录 Luminet Auth",
	"hb zyese logout":    "删掉本机保存的打飞机令牌",
	"hb zyese me":        "我是谁、应用是否获准、能玩哪些模式",
	"hb zyese stats":     "我的战绩",
	"hb zyese rank":      "排行榜（默认今天、英文）",
	"hb zyese hell":      "地狱模式：解锁进度和今天还剩几次",
	"hb zyese event":     "当前的打字活动",
	"hb zyese play":      "开一局（全屏）",
	"hb help":            "查看某个命令的帮助",
	"hb completion":      "生成命令补全脚本（niu、bash、zsh、fish 等）",
}

// groups are the sections of the top-level help, in order.
var groups = []struct{ id, title string }{
	{"account", "账号"},
	{"lafish", "lafish（hb.lafi.sh）"},
	{"ldc", "LDC（credit.linux.do）"},
	{"unsnow", "Unsnow（hb.unsnow.org）"},
	{"drip", "Drip（drip.abnt.it）"},
	{"zyese", "打飞机（zyese.xyz）"},
	{"ai", "AI 助手"},
}

var groupOf = map[string]string{
	"login": "account", "logout": "account", "whoami": "account",
	"square": "lafish", "send": "lafish", "sent": "lafish", "received": "lafish", "balance": "lafish", "withdraw": "lafish", "judge": "lafish", "watch": "lafish", "notify": "lafish", "play": "lafish", "claim": "lafish", "redeem": "lafish", "kddb": "lafish", "assets": "lafish",
	"ldc":    "ldc",
	"unsnow": "unsnow", "drip": "drip", "zyese": "zyese", "mcp": "ai",
}

// flagError says what was wrong with the options, in Chinese, and where the
// help is.
func flagError(c *cobra.Command, err error) error {
	msg := err.Error()
	for _, t := range []struct{ prefix, zh string }{
		{"flag needs an argument: ", "选项 %s 后面要跟一个值"},
		{"unknown flag: ", "没有这个选项：%s"},
		{"unknown shorthand flag: ", "没有这个短选项：%s"},
		{"bad flag syntax: ", "选项写法不对：%s"},
	} {
		if strings.HasPrefix(msg, t.prefix) {
			msg = fmt.Sprintf(t.zh, strings.TrimPrefix(msg, t.prefix))
			break
		}
	}
	if strings.HasPrefix(msg, "invalid argument ") {
		msg = "选项的值不对：" + strings.TrimPrefix(msg, "invalid argument ")
	}
	return fmt.Errorf("%s（用法见 %s --help）", msg, c.CommandPath())
}

// polish gives the whole tree its help screens: the template, the groups, one
// line per command, and Chinese for the options and the commands cobra adds.
func polish(root *cobra.Command) {
	root.InitDefaultHelpCmd()
	root.InitDefaultCompletionCmd()
	root.InitDefaultVersionFlag()
	for _, g := range groups {
		root.AddGroup(&cobra.Group{ID: g.id, Title: g.title})
	}
	root.SetFlagErrorFunc(flagError)
	if c, _, err := root.Find([]string{"completion"}); err == nil && c.Name() == "completion" {
		c.Long = "生成命令补全脚本，让 Tab 能补全 hb 的命令、选项和站点名。\n用哪个 shell 就看对应子命令的说明；niubash 用 niu。"
		c.AddCommand(newCompletionNiuCmd())
	}
	addCompletions(root)
	for _, c := range root.Commands() {
		c.GroupID = groupOf[c.Name()]
	}
	var walk func(*cobra.Command)
	walk = func(c *cobra.Command) {
		c.SetUsageTemplate(usageTemplate)
		if s, ok := shorts[c.CommandPath()]; ok {
			// A long Short is cut down; what it said stays in Long if there is none.
			if c.Long == "" && c.Short != s && len([]rune(c.Short)) > len([]rune(s)) {
				c.Long = c.Short
			}
			c.Short = s
		}
		c.InitDefaultHelpFlag()
		c.Flags().VisitAll(localizeFor(c))
		c.PersistentFlags().VisitAll(localizeFor(c))
		for _, sub := range c.Commands() {
			walk(sub)
		}
	}
	walk(root)
	for _, shell := range []string{"bash", "zsh", "fish", "powershell"} {
		if c, _, err := root.Find([]string{"completion", shell}); err == nil && c.Name() == shell {
			c.Short = "生成 " + shell + " 的补全脚本"
		}
	}
}

func localize(f *pflag.Flag) {
	if u, ok := flagUsage[f.Name]; ok {
		f.Usage = u
	}
}

// flagUsageFor is a flag's line for one command, where the same name means
// something else elsewhere (--mode, --interval).
var flagUsageFor = map[string]map[string]string{
	"hb judge pull":       {"version": "第几版（默认最新）"},
	"hb judge try":        {"version": "第几版（默认最新能用的）", "input": "提交的内容（必填）"},
	"hb judge withdraw":   {"version": "核对要撤回的是第几版（默认就是能撤回的那一版）"},
	"hb send":             {"mode": sendModeUsage, "interval": sendPauseUsage},
	"hb send resume":      {"mode": sendModeUsage, "interval": sendPauseUsage},
	"hb drip send":        {"mode": dripModeUsage, "interval": dripPauseUsage},
	"hb drip send resume": {"mode": dripModeUsage, "interval": dripPauseUsage},
	"hb zyese play":       {"mode": "模式：en 英文 | zh 中文 | ja 日文 | hell-en 地狱·英文 | hell-zh 地狱·中文", "trace": "把服务器发来的每条消息记到这个文件（排查用；不含令牌）"},
	"hb zyese rank":       {"mode": "模式：en 英文 | zh 中文 | ja 日文 | hell-en | hell-zh（活动榜 event 只有 en、zh）"},
}

func localizeFor(c *cobra.Command) func(*pflag.Flag) {
	return func(f *pflag.Flag) {
		localize(f)
		if u, ok := flagUsageFor[c.CommandPath()][f.Name]; ok {
			f.Usage = u
		}
	}
}
