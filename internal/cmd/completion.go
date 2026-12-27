package cmd

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"hb/internal/browser"
	"hb/internal/provider"
)

// What Tab offers. cobra answers `hb __complete <words> <current>`; the shells'
// scripts ask it. Values are offered where there is a short list to pick from
// (sites, login methods, modes). Never a passcode, a link or a packet id: a
// completion must not help to guess one.

// niuScript is the compdef-protocol bridge for niubash, whose Tab does not run
// `complete -F` functions yet (docs/src/external-completion-providers.md in
// unixwin/niubash): NIU_COMP_WORDS and NIU_COMP_CWORD in, NIU_COMP_RESULT out,
// one `value<TAB>description` per line, which is what `hb __complete` prints.
const niuScript = `# hb 在 niubash 里的补全（compdef 协议），用法见 hb completion niu --help。
_hb_niu_comp() {
    local -a words args
    local cur out line i
    words=($NIU_COMP_WORDS)
    cur=
    [ "$NIU_COMP_CWORD" -lt "${#words[@]}" ] && cur=${words[$NIU_COMP_CWORD]}
    args=()
    i=1
    while [ "$i" -lt "$NIU_COMP_CWORD" ]; do
        args+=("${words[$i]}")
        i=$((i + 1))
    done
    out=$(hb __complete "${args[@]}" "$cur" 2>/dev/null) || return 0
    NIU_COMP_RESULT=
    while IFS= read -r line; do
        case "$line" in
            "" | :[0-9]*) ;;
            *) NIU_COMP_RESULT="$NIU_COMP_RESULT$line"$'\n' ;;
        esac
    done <<< "$out"
}
__hb_nl=$'\n'
NIU_COMPDEFS="${NIU_COMPDEFS:+$NIU_COMPDEFS$__hb_nl}hb:_hb_niu_comp"
unset __hb_nl
`

// niuRC is what goes in ~/.niubashrc.
const niuRC = `  if command -v hb >/dev/null 2>&1; then
    __hb_c=$(hb completion niu 2>/dev/null)
    case "$__hb_c" in "# hb "*) eval "$__hb_c" ;; esac
    unset __hb_c
  fi
`

func newCompletionNiuCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "niu",
		Short: "生成 niubash 的补全脚本（compdef 协议）",
		Long: "输出 niubash 的补全脚本。niubash 的 Tab 目前不执行 `complete -F` 函数，要走它自己的 compdef 协议，\n" +
			"所以不能用 bash 的补全脚本。把下面这段加到 ~/.niubashrc（niubash 读不了 source <(...)，所以用 eval；\n" +
			"hb 不在 PATH 里或版本太旧时，这段会静默跳过）：\n\n" + niuRC + "\n" +
			"之后新开的 niubash 里，hb 的命令、选项、站点名和选项的取值都能用 Tab 补全。\n" +
			"口令、链接和红包编号不会被补全：补全不该帮人猜口令。",
		Args: cobra.NoArgs,
		Run: func(cmd *cobra.Command, _ []string) {
			fmt.Fprint(cmd.OutOrStdout(), niuScript)
		},
	}
}

// described is a value with its description, as cobra wants it.
func described(pairs ...string) []cobra.Completion {
	out := make([]cobra.Completion, 0, len(pairs)/2)
	for i := 0; i+1 < len(pairs); i += 2 {
		out = append(out, cobra.CompletionWithDesc(pairs[i], pairs[i+1]))
	}
	return out
}

func siteNames(_ *cobra.Command, args []string, _ string) ([]cobra.Completion, cobra.ShellCompDirective) {
	if len(args) > 0 {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	var out []cobra.Completion
	for _, n := range provider.Names() {
		out = append(out, n)
	}
	return out, cobra.ShellCompDirectiveNoFileComp
}

func directories(*cobra.Command, []string, string) ([]cobra.Completion, cobra.ShellCompDirective) {
	return nil, cobra.ShellCompDirectiveFilterDirs
}

func choices(pairs ...string) func(*cobra.Command, []string, string) ([]cobra.Completion, cobra.ShellCompDirective) {
	return func(*cobra.Command, []string, string) ([]cobra.Completion, cobra.ShellCompDirective) {
		return described(pairs...), cobra.ShellCompDirectiveNoFileComp
	}
}

// addCompletions says what each command and option completes to.
func addCompletions(root *cobra.Command) {
	find := func(path ...string) *cobra.Command {
		c, _, err := root.Find(path)
		if err != nil || c == root {
			panic("completion: no command " + strings.Join(path, " "))
		}
		return c
	}
	for _, name := range []string{"login", "logout", "whoami"} {
		find(name).ValidArgsFunction = siteNames
	}
	// a link, a packet id or a passcode is the person's to type
	for _, path := range [][]string{{"watch"}, {"withdraw"}, {"send"}, {"send", "fields"}, {"play"}, {"claim"}, {"redeem"}, {"kddb"}, {"unsnow", "check"}, {"drip", "show"}, {"drip", "topic"}, {"drip", "find"}, {"drip", "claim"}, {"drip", "live"}, {"drip", "close"}, {"drip", "add-code"}, {"drip", "payout"}, {"drip", "transfer"}, {"drip", "send"}, {"drip", "send", "fields"}, {"judge", "pull"}, {"judge", "try"}, {"judge", "withdraw"}, {"judge", "listing"}, {"judge", "notice"}, {"ldc", "add"}, {"ldc", "pay"}, {"ldc", "order"}} {
		find(path...).ValidArgsFunction = cobra.NoFileCompletions
	}
	reg := func(c *cobra.Command, flag string, fn func(*cobra.Command, []string, string) ([]cobra.Completion, cobra.ShellCompDirective)) {
		if err := c.RegisterFlagCompletionFunc(flag, fn); err != nil {
			panic(err)
		}
	}
	for _, name := range []string{"remove", "link"} {
		find("ldc", name).ValidArgsFunction = appAliases
	}
	find("ldc", "transfer").ValidArgsFunction = func(c *cobra.Command, args []string, s string) ([]cobra.Completion, cobra.ShellCompDirective) {
		if len(args) > 1 {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		return appAliasFlag(c, args, s)
	}
	for _, name := range []string{"pay", "order"} {
		reg(find("ldc", name), "app", appAliasFlag)
	}
	for _, name := range []string{"init", "check", "deploy"} {
		find("judge", name).ValidArgsFunction = directories
	}
	if err := find("judge", "pull").MarkFlagDirname("dir"); err != nil {
		panic(err)
	}
	reg(find("judge", "square"), "tab", choices("all", "全部", "featured", "站长精选"))
	reg(find("judge", "square"), "sort", choices("recent", "最近", "used", "用得多"))
	reg(find("square"), "status", choices("active", "进行中", "upcoming", "快开了", "ended", "结束了", "all", "全部"))
	reg(find("square"), "type", choices("all", "全部", "ldc", "LDC", "fixed", "固定金额", "custom", "自定金额", "random", "随机金额", "timed_draw", "限时开奖"))
	for _, name := range []string{"add", "remove"} {
		find("notify", name).ValidArgsFunction = func(_ *cobra.Command, args []string, _ string) ([]cobra.Completion, cobra.ShellCompDirective) {
			if len(args) > 0 {
				return nil, cobra.ShellCompDirectiveNoFileComp
			}
			return described("ntfy", "ntfy.sh 或自己的服务器", "bark", "iPhone 上的 Bark"), cobra.ShellCompDirectiveNoFileComp
		}
	}
	reg(find("watch"), "notify", choices("off", "不弹", "manual", "只弹要你自己动手的", "all", "领到和报上名的也弹"))
	for _, name := range []string{"status", "resume", "export"} {
		find("send", name).ValidArgsFunction = func(_ *cobra.Command, args []string, _ string) ([]cobra.Completion, cobra.ShellCompDirective) {
			var pairs []string
			if all, err := batches(); err == nil && (len(args) == 0 || name == "export") {
				for _, b := range all[:min(len(all), 20)] {
					pairs = append(pairs, b.ID, b.summary())
				}
			}
			return described(pairs...), cobra.ShellCompDirectiveNoFileComp
		}
	}
	for _, name := range []string{"status", "resume", "export"} {
		find("drip", "send", name).ValidArgsFunction = func(_ *cobra.Command, args []string, _ string) ([]cobra.Completion, cobra.ShellCompDirective) {
			var pairs []string
			if origin, err := dripOrigin(); err == nil && (len(args) == 0 || name == "export") {
				if all, err := batchesOf(origin); err == nil {
					for _, b := range all[:min(len(all), 20)] {
						pairs = append(pairs, b.ID, b.summary())
					}
				}
			}
			return described(pairs...), cobra.ShellCompDirectiveNoFileComp
		}
	}
	reg(find("drip", "close"), "batch", func(c *cobra.Command, _ []string, s string) ([]cobra.Completion, cobra.ShellCompDirective) {
		return find("drip", "send", "status").ValidArgsFunction(c, nil, s)
	})
	reg(find("drip", "square"), "by", cobra.NoFileCompletions)
	reg(find("drip", "transfer"), "remark", cobra.NoFileCompletions)
	reg(find("drip", "transfer"), "id", cobra.NoFileCompletions)
	reg(find("drip", "send", "export"), "as", choices("url", "网页", "md", "帖子", "csv", "表格"))
	reg(find("drip", "send", "export"), "only", cobra.NoFileCompletions)
	for _, c := range []*cobra.Command{find("drip", "send"), find("drip", "send", "resume")} {
		reg(c, "source", choices("雨额", "我的雨额", "LDC", "我的商户直发"))
		reg(c, "mode", choices("拼手气", "随机金额", "均分", "每份一样多"))
		reg(c, "deadline", choices("1h", "1 小时", "6h", "6 小时", "24h", "1 天", "3d", "3 天", "7d", "7 天"))
		for _, flag := range []string{"title", "amount", "count", "password", "set", "interval"} {
			reg(c, flag, cobra.NoFileCompletions)
		}
	}
	var forms []string
	for _, f := range shareForms {
		forms = append(forms, f.id, f.name)
	}
	reg(find("send", "export"), "as", choices(forms...))
	reg(find("send", "export"), "size", choices("300", "300 × 400", "360", "360 × 480", "420", "420 × 560"))
	reg(find("send", "export"), "link", choices("page", "红包页", "post", "社区里的红包站主贴"))
	reg(find("send", "export"), "layout", choices("grid", "网格", "carousel", "画廊", "none", "不排"))
	reg(find("send", "export"), "only", cobra.NoFileCompletions)
	for _, c := range []*cobra.Command{find("send"), find("send", "resume")} {
		reg(c, "source", choices("🐟", "我的🐟额", "LDC", "我的商户直发"))
		reg(c, "mode", choices("拼手气", "随机金额", "均分", "每份一样多", "自定义", "写好每份多少", "限时开奖", "先报名再开奖"))
		for _, flag := range []string{"title", "amount", "count", "deadline", "password", "set", "from", "interval"} {
			reg(c, flag, cobra.NoFileCompletions)
		}
	}
	reg(find("sent"), "status", choices("all", "全部", "draft", "草稿", "active", "进行中", "ended", "结束了"))
	reg(find("received"), "status", choices("all", "全部", "active", "进行中", "ended", "结束了"))
	reg(find("login"), "method", choices(
		"token", "个人令牌",
		"ext", "浏览器扩展：用日常浏览器里已有的登录",
		"paste", "手动粘贴 cookie",
		"clean", "独立的干净浏览器",
		"clone", "已弃用：复制日常浏览器的 profile（新版 Chrome/Edge 读不到）",
	))
	reg(find("login"), "browser", func(*cobra.Command, []string, string) ([]cobra.Completion, cobra.ShellCompDirective) {
		var out []cobra.Completion
		for _, id := range strings.Split(browser.KindIDs(), "|") {
			out = append(out, id)
		}
		return out, cobra.ShellCompDirectiveDefault // or a path to an exe
	})
	for _, name := range []string{"play", "kddb"} {
		reg(find(name), "render", choices("auto", "按终端自动选", "glyph", "字符图标", "sprite", "像素图标（要真彩色终端）"))
	}
	reg(find("play"), "mode", choices(
		"auto", "按红包的附带网页识别", "tui", "全屏游戏", "cli", "安静的一行一个命令", "text", "文字模式", "web", "网页宿主（还没实现）",
	))
}
