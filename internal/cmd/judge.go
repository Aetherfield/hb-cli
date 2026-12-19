package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"hb/internal/auth"
	"hb/internal/httpx"
	"hb/internal/provider/lafish"
	"hb/internal/ui"
)

// judgeManifest is judge.json: which 判定器 the directory is, or what a new
// one will be called.
type judgeManifest struct {
	ID          string `json:"id,omitempty"`
	Name        string `json:"name,omitempty"`
	Description string `json:"description,omitempty"`
	BasedOn     string `json:"basedOn,omitempty"`
}

func newJudgeCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "judge",
		Short: "在本地写 lafish 代码判定器",
		Long: `在自己的编辑器里写 lafish 代码判定器，用命令行检查、部署、试跑。

一个判定器是一个目录：judge.js（代码）、tests.json（测试）、judge.json（名字和编号）。

  hb judge init 猜口令      新建一个目录，里面是能跑的示例
  hb judge check 猜口令     在站上跑测试，不保存
  hb judge deploy 猜口令    部署成新的一版
  hb judge try --input "hello world"   在那个目录里试一次，不花钱

个人令牌和 cookie 登录都能写自己的判定器。判定器广场（listing）和公告（notice）只认 cookie 登录：
代码公开以后收不回来，所以 lafish 不让令牌做。`,
	}
	cmd.AddCommand(
		newJudgeInitCmd(),
		newJudgeCheckCmd(),
		newJudgeDeployCmd(),
		newJudgeTryCmd(),
		newJudgePullCmd(),
		newJudgeMineCmd(),
		newJudgeSquareCmd(),
		newJudgeWithdrawCmd(),
		newJudgeListingCmd(),
		newJudgeNoticeCmd(),
	)
	return cmd
}

// judgeSession opens lafish for one's own 判定器, by token or cookie. page is
// for what lafish leaves to its page, which only the cookie can do.
func judgeSession(ctx context.Context, page bool) (lafishSession, error) {
	ls, err := claimSession(ctx)
	if errors.Is(err, auth.ErrNoSession) {
		return ls, errors.New("还没有登录 lafish：先运行 `hb login lafish`")
	}
	if err == nil && page && ls.s.Token != "" {
		return ls, errors.New("这个操作 lafish 不让个人令牌做：到判定器的网页上改，或者用 cookie 登录（`hb login lafish --method ext`）")
	}
	return ls, err
}

// judgeError says what to do about the answers a 判定器 command meets.
func judgeError(err error) error {
	var ae *lafish.APIError
	if !errors.As(err, &ae) {
		return err
	}
	switch {
	case ae.ByToken && ae.Status == http.StatusUnauthorized && ae.Code != "INVALID_PERSONAL_TOKEN":
		return errors.New("这个 lafish 站点还不让个人令牌写判定器；可以用 cookie 登录（`hb login lafish --method ext`）")
	case ae.Code == "JUDGE_NOT_FOUND":
		return errors.New("没有找到这个判定器：编号不对，或者它不是你的、也没有公开")
	case ae.Status == http.StatusTooManyRequests && ae.Message != "":
		return errors.New(sanitizeText(ae.Message, 200))
	}
	return err
}

var judgeIDRe = regexp.MustCompile(`^[0-9a-fA-F]{8}(-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}$`)

// parseJudgeID takes an id or the address of a 判定器's page on this site.
func parseJudgeID(s string) (string, error) {
	id := strings.TrimSpace(s)
	if rest, ok := strings.CutPrefix(id, lafish.Origin()+"/judges/"); ok {
		id = rest
		if i := strings.IndexAny(id, "/?#"); i >= 0 {
			id = id[:i]
		}
	}
	if !judgeIDRe.MatchString(id) {
		return "", fmt.Errorf("%q 不是判定器编号，也不是 %s 上判定器的地址", sanitizeText(s, 80), lafish.Origin())
	}
	return strings.ToLower(id), nil
}

func judgeLink(id string) string { return lafish.Origin() + "/judges/" + sanitizeText(id, 40) }

func judgeNotFound(err error) bool {
	var ae *lafish.APIError
	return errors.As(err, &ae) && ae.Code == "JUDGE_NOT_FOUND"
}

func argOr(args []string, def string) string {
	if len(args) > 0 {
		return args[0]
	}
	return def
}

func writeManifest(dir string, m judgeManifest) error {
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "judge.json"), append(b, '\n'), 0o644)
}

// writeWorkspace writes a 判定器's three files; when one is there already and
// force is not given, it writes none.
func writeWorkspace(dir, code, tests string, m judgeManifest, force bool) error {
	if !force {
		for _, name := range []string{"judge.js", "tests.json", "judge.json"} {
			if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
				return fmt.Errorf("%s 已经有了，没有动它；要覆盖加 --force", filepath.Join(dir, name))
			} else if !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "judge.js"), []byte(code), 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "tests.json"), []byte(tests), 0o644); err != nil {
		return err
	}
	return writeManifest(dir, m)
}

func readManifest(dir string) (judgeManifest, error) {
	var m judgeManifest
	b, err := os.ReadFile(filepath.Join(dir, "judge.json"))
	if errors.Is(err, os.ErrNotExist) {
		return m, nil
	}
	if err != nil {
		return m, err
	}
	if err := json.Unmarshal(b, &m); err != nil {
		return m, fmt.Errorf("judge.json 不是合法的 JSON：%w", err)
	}
	return m, nil
}

func readJudgeWorkspace(dir string) (code, tests string, m judgeManifest, err error) {
	c, err := os.ReadFile(filepath.Join(dir, "judge.js"))
	if err != nil {
		return "", "", m, fmt.Errorf("读不到 judge.js：%w", err)
	}
	t, err := os.ReadFile(filepath.Join(dir, "tests.json"))
	if err != nil {
		return "", "", m, fmt.Errorf("读不到 tests.json：%w", err)
	}
	m, err = readManifest(dir)
	return string(c), string(t), m, err
}

// lafish's limits on a 判定器's name and line, in characters.
const (
	judgeNameMax = 20
	judgeDescMax = 60
)

func checkNewJudge(m judgeManifest) error {
	switch {
	case strings.TrimSpace(m.Name) == "":
		return errors.New("新判定器要有名字：写在 judge.json 的 name 里，或者用 --name")
	case utf8.RuneCountInString(strings.TrimSpace(m.Name)) > judgeNameMax:
		return fmt.Errorf("判定器的名字最多 %d 个字", judgeNameMax)
	case utf8.RuneCountInString(strings.TrimSpace(m.Description)) > judgeDescMax:
		return fmt.Errorf("判定器的说明最多 %d 个字", judgeDescMax)
	}
	return nil
}

func newJudgeInitCmd() *cobra.Command {
	var name, desc string
	var force bool
	cmd := &cobra.Command{
		Use:   "init [目录]",
		Short: "新建一个判定器目录，里面是能跑的示例",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir := argOr(args, ".")
			if name == "" {
				abs, err := filepath.Abs(dir)
				if err != nil {
					return err
				}
				name = filepath.Base(abs)
				if r := []rune(name); len(r) > judgeNameMax {
					name = string(r[:judgeNameMax])
				}
			}
			m := judgeManifest{Name: name, Description: desc}
			if err := checkNewJudge(m); err != nil {
				return err
			}
			if err := writeWorkspace(dir, starterJudgeJS, starterTestsJSON, m, force); err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if flagJSON {
				return json.NewEncoder(out).Encode(map[string]any{"dir": dir, "files": []string{"judge.js", "tests.json", "judge.json"}})
			}
			fmt.Fprintf(out, "%s 已新建 %s\n", ui.For(out).Mark(true), dir)
			fmt.Fprintf(out, "  改 judge.js 和 tests.json，再运行 hb judge check %[1]s，通过后 hb judge deploy %[1]s\n", dir)
			return nil
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "判定器的名字，最多 20 个字（默认用目录名）")
	cmd.Flags().StringVar(&desc, "desc", "", "一句说明，最多 60 个字")
	cmd.Flags().BoolVar(&force, "force", false, "覆盖已有的文件")
	return cmd
}

func newJudgeSquareCmd() *cobra.Command {
	var tab, sort string
	var limit int
	cmd := &cobra.Command{
		Use:     "square",
		Aliases: []string{"ls"},
		Short:   "看判定器广场",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if tab != "all" && tab != "featured" {
				return errors.New("--tab 只能是 all 或 featured")
			}
			if sort != "recent" && sort != "used" {
				return errors.New("--sort 只能是 recent 或 used")
			}
			if limit < 1 {
				return errors.New("--limit 至少是 1")
			}
			ls, err := publicSession(cmd.Context())
			if err != nil {
				return err
			}
			items, more, err := squareJudges(cmd.Context(), ls, lafish.JudgeSquareOptions{Tab: tab, Sort: sort}, limit)
			if err != nil {
				return judgeError(err)
			}
			out := cmd.OutOrStdout()
			if flagJSON {
				return json.NewEncoder(out).Encode(map[string]any{"items": items, "more": more})
			}
			showSquareJudges(out, items, more)
			return nil
		},
	}
	cmd.Flags().StringVar(&tab, "tab", "all", "看哪些：all 全部 | featured 站长精选")
	cmd.Flags().StringVar(&sort, "sort", "recent", "排序：recent 最近 | used 用得多")
	cmd.Flags().IntVar(&limit, "limit", 20, "最多看几个")
	return cmd
}

func squareJudges(ctx context.Context, ls lafishSession, opts lafish.JudgeSquareOptions, limit int) (items []lafish.SquareJudge, more bool, err error) {
	items = []lafish.SquareJudge{}
	for {
		page, err := ls.lf.ListSquareJudges(ctx, ls.s, opts)
		if err != nil {
			return nil, false, err
		}
		items = append(items, page.Items...)
		opts.Cursor = page.NextCursor
		more = page.NextCursor != "" && len(page.Items) > 0
		if len(items) > limit {
			return items[:limit], true, nil
		}
		if !more || len(items) == limit {
			return items, more, nil
		}
	}
}

func showSquareJudges(out io.Writer, items []lafish.SquareJudge, more bool) {
	u := ui.For(out)
	if len(items) == 0 {
		fmt.Fprintln(out, u.Dim("判定器广场里现在没有"))
		return
	}
	for i, j := range items {
		var tags []string
		for _, t := range []struct {
			on   bool
			text string
		}{{j.Featured, "精选"}, {j.Network, "联网"}, {j.Updating > 0, "在更新"}, {j.Old, "旧规则"}, {j.Outdated, "过时"}} {
			if t.on {
				tags = append(tags, t.text)
			}
		}
		line := fmt.Sprintf("%2d. %s  @%s", i+1, u.Bold(sanitizeText(j.Name, 40)), sanitizeText(j.Author.Username, 60))
		if len(tags) > 0 {
			line += "  " + u.Warn(strings.Join(tags, " · "))
		}
		fmt.Fprintln(out, line)
		if d := sanitizeText(j.Description, 120); d != "" {
			fmt.Fprintln(out, "    "+d)
		}
		fmt.Fprintln(out, u.Dim(fmt.Sprintf("    红包 %d · 判定 %d · 领取 %d", j.Stats.Hongbao, j.Stats.Judged, j.Stats.Claimed)))
		fmt.Fprintln(out, "    "+judgeLink(j.ID))
	}
	if more {
		fmt.Fprintln(out, u.Dim("还有更多，把 --limit 调大可以多看几个"))
	}
}

func newJudgeMineCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "mine",
		Short: "我的判定器",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ls, err := judgeSession(cmd.Context(), false)
			if err != nil {
				return err
			}
			items, err := ls.lf.ListMyJudges(cmd.Context(), ls.s)
			if err != nil {
				return judgeError(err)
			}
			out := cmd.OutOrStdout()
			if flagJSON {
				if items == nil {
					items = []lafish.MyJudge{}
				}
				return json.NewEncoder(out).Encode(map[string]any{"items": items})
			}
			u := ui.For(out)
			if len(items) == 0 {
				fmt.Fprintln(out, u.Dim("你还没有判定器；用 hb judge init 新建一个"))
				return nil
			}
			for i, j := range items {
				state := "还没有能用的版本"
				if j.Usable != nil {
					state = fmt.Sprintf("能用第 %d 版", j.Usable.N)
				}
				if j.Latest != nil && !j.Latest.Passed {
					state += fmt.Sprintf(" · 最新的第 %d 版没过测试", j.Latest.N)
				}
				public := "结束后公开"
				if j.CodePublic == "always" {
					public = "代码一直公开"
				}
				if j.Listed {
					public = "在广场里"
				}
				fmt.Fprintf(out, "%2d. %s  %s\n", i+1, u.Bold(sanitizeText(j.Name, 40)), state)
				fmt.Fprintln(out, u.Dim(fmt.Sprintf("    %s · 开过 %d 个红包", public, j.Opened)))
				fmt.Fprintln(out, "    "+judgeLink(j.ID))
			}
			return nil
		},
	}
}

func newJudgePullCmd() *cobra.Command {
	var version int
	var dir string
	var fork, force bool
	cmd := &cobra.Command{
		Use:   "pull <判定器>",
		Short: "把判定器的代码拿到本地",
		Long: `把一个判定器的代码拿到本地目录。<判定器> 是编号或它网页的地址。

自己的：代码、测试和编号都拿回来，改完 hb judge deploy 就是它的下一版；加 --fork 则当成新的。
别人的：只拿得到公开的代码，拿不到测试；部署时会新建一个你自己的，并记下是从哪个改来的。`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := parseJudgeID(args[0])
			if err != nil {
				return err
			}
			if cmd.Flags().Changed("version") && version < 1 {
				return errors.New("--version 从 1 开始")
			}
			ctx := cmd.Context()
			ls, err := publicSession(ctx)
			if err != nil {
				return err
			}
			p, err := pullJudge(ctx, ls, id, version)
			if err != nil {
				return judgeError(err)
			}
			if fork || !p.own {
				p.m.ID, p.m.BasedOn = "", id
			}
			if dir == "" {
				dir = "judge-" + id[:8]
			}
			if err := writeWorkspace(dir, p.code, p.tests, p.m, force); err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if flagJSON {
				return json.NewEncoder(out).Encode(map[string]any{"dir": dir, "id": id, "version": p.n, "own": p.own, "fork": p.m.ID == ""})
			}
			u := ui.For(out)
			fmt.Fprintf(out, "%s 「%s」第 %d 版已放到 %s\n", u.Mark(true), sanitizeText(p.m.Name, 40), p.n, dir)
			if !p.own {
				fmt.Fprintln(out, "  别人的测试拿不到，tests.json 是空的，部署前自己写几条。拿来用之前先读一遍代码")
			}
			return nil
		},
	}
	cmd.Flags().IntVar(&version, "version", 0, "第几版（默认最新）")
	cmd.Flags().StringVar(&dir, "dir", "", "放到哪个目录（默认 judge-<编号前 8 位>）")
	cmd.Flags().BoolVar(&fork, "fork", false, "当成新的判定器：部署时新建，不动原来的")
	cmd.Flags().BoolVar(&force, "force", false, "覆盖目录里已有的文件")
	return cmd
}

type pulledJudge struct {
	code, tests string
	n           int
	own         bool
	m           judgeManifest
}

// pullJudge reads one's own 判定器 with its tests, or the public code of
// someone else's.
func pullJudge(ctx context.Context, ls lafishSession, id string, version int) (pulledJudge, error) {
	if ls.s.Token != "" || len(ls.s.Cookies) > 0 {
		my, err := ls.lf.GetMyJudge(ctx, ls.s, id)
		if err == nil {
			n := version
			if n == 0 {
				if my.Latest == nil {
					return pulledJudge{}, errors.New("这个判定器还没有部署过")
				}
				n = my.Latest.N
			}
			v, err := ls.lf.GetMyJudgeVersion(ctx, ls.s, id, n)
			if err != nil {
				return pulledJudge{}, err
			}
			return pulledJudge{code: v.Code, tests: v.Tests, n: n, own: true,
				m: judgeManifest{ID: id, Name: my.Name, Description: my.Description}}, nil
		}
		if !judgeNotFound(err) {
			return pulledJudge{}, err
		}
	}
	page, err := ls.lf.GetJudgePage(ctx, ls.s, id)
	if err != nil {
		return pulledJudge{}, err
	}
	p := pulledJudge{tests: "{\n  \"tests\": []\n}\n", m: judgeManifest{Name: page.Name, Description: page.Description}}
	if page.Version != nil {
		p.n, p.code = page.Version.N, page.Version.Code
	}
	if version > 0 && version != p.n {
		v, err := ls.lf.GetJudgeVersionCode(ctx, ls.s, id, version)
		if err != nil {
			return pulledJudge{}, err
		}
		p.n, p.code = version, v.Code
	}
	if p.code == "" {
		return pulledJudge{}, errors.New("它的代码现在没有公开，拿不到")
	}
	return p, nil
}

func renderJudgeCheck(out io.Writer, res lafish.JudgeCheckResult) error {
	var failed error
	if !res.Passed {
		failed = errors.New("测试没有通过")
	}
	if flagJSON {
		if err := json.NewEncoder(out).Encode(res); err != nil {
			return err
		}
		return failed
	}
	u := ui.For(out)
	say := func(label, text string) { fmt.Fprintf(out, "  %s%s\n", label, sanitizeText(text, 300)) }
	passed := 0
	for _, t := range res.Tests {
		if t.Passed {
			passed++
		}
		ms := ""
		if t.Ms != nil {
			ms = u.Dim(fmt.Sprintf("  %d ms", *t.Ms))
		}
		fmt.Fprintf(out, "%s %s%s\n", u.Mark(t.Passed), sanitizeText(t.Name, 100), ms)
		if t.Problem != "" {
			say("  ", t.Problem)
		}
	}
	if res.LoadProblem != "" {
		say("", res.LoadProblem)
	}
	if res.TestsProblem != "" {
		say("tests.json：", res.TestsProblem)
	}
	for _, p := range res.Problems {
		say(fmt.Sprintf("judge.js 第 %d 行：", p.Line), p.Message)
	}
	for _, p := range res.DeclarationProblems {
		say("声明：", p)
	}
	for _, p := range res.NetworkProblems {
		say("联网：", p)
	}
	for _, t := range res.Unstable {
		say("两次跑的结果不一样：", t)
	}
	for _, r := range res.Reminders {
		say("提醒：", r)
	}
	result := u.Good("通过")
	if failed != nil {
		result = u.Bad("没有通过")
	}
	fmt.Fprintf(out, "%s：%d 个测试，过了 %d 个 · 今天还能部署 %d 次新代码\n", result, len(res.Tests), passed, res.DeploysLeft)
	if res.Judge != nil {
		fmt.Fprintf(out, "「%s」第 %d 版  %s\n", sanitizeText(res.Judge.Name, 40), res.Judge.Version, judgeLink(res.Judge.ID))
	}
	return failed
}

func newJudgeCheckCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "check [目录]",
		Short: "在站上跑测试，不保存成版本",
		Long: `把 judge.js 和 tests.json 交给 lafish 跑一遍测试，不建判定器，也不留版本。

第一次跑的新代码也占当天的一次部署次数，这是 lafish 的算法；同样的代码再跑不占。`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			code, tests, _, err := readJudgeWorkspace(argOr(args, "."))
			if err != nil {
				return err
			}
			ls, err := judgeSession(cmd.Context(), false)
			if err != nil {
				return err
			}
			res, err := ls.lf.CheckOrDeployJudge(cmd.Context(), ls.s, lafish.JudgeCheckInput{Code: code, Tests: tests})
			if err != nil {
				return judgeError(err)
			}
			return renderJudgeCheck(cmd.OutOrStdout(), res)
		},
	}
}

func newJudgeDeployCmd() *cobra.Command {
	var name, desc string
	var yes bool
	cmd := &cobra.Command{
		Use:   "deploy [目录]",
		Short: "跑测试并部署成新的一版",
		Long: `跑测试，并把代码部署成判定器的新一版。judge.json 里有编号就部署到那一个；
没有就新建一个，并把编号写回 judge.json。

新建的判定器「结束后公开」、不进判定器广场。测试没过的版本也会留下，但不能拿来发红包。
新版本要等你在网页上用它开一个红包，别人才用得到。`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir := argOr(args, ".")
			code, tests, m, err := readJudgeWorkspace(dir)
			if err != nil {
				return err
			}
			made := m.ID == ""
			target := &lafish.JudgeCheckTarget{}
			if made {
				if name != "" {
					m.Name = name
				}
				if desc != "" {
					m.Description = desc
				}
				if err := checkNewJudge(m); err != nil {
					return err
				}
				target.Name, target.Description, target.BasedOn = m.Name, m.Description, m.BasedOn
			} else {
				if name != "" || desc != "" {
					return errors.New("已有的判定器改名字和说明要到网页上；--name 和 --desc 只在新建时用")
				}
				if target.ID, err = parseJudgeID(m.ID); err != nil {
					return fmt.Errorf("judge.json 的 id 不对：%w", err)
				}
			}
			ctx := cmd.Context()
			ls, err := judgeSession(ctx, false)
			if err != nil {
				return err
			}
			if !made {
				my, err := ls.lf.GetMyJudge(ctx, ls.s, target.ID)
				if err != nil {
					return judgeError(err)
				}
				if my.Listed && my.Featured == nil {
					q := fmt.Sprintf("「%s」在判定器广场里：部署新版后，别人暂时不能选它发红包，直到你用新版开一个红包，或者撤回。部署？", oneLine(my.Name))
					if err := confirmAs(q, "部署", "没有部署", yes); err != nil {
						return err
					}
				}
			}
			res, err := ls.lf.CheckOrDeployJudge(ctx, ls.s, lafish.JudgeCheckInput{Code: code, Tests: tests, Judge: target})
			if err != nil {
				// a copy may name only one that is in the 广场 now, or one's own
				if made && m.BasedOn != "" && judgeNotFound(err) {
					return errors.New("改自的那个判定器现在不在广场里，lafish 不让标成它的改版：删掉 judge.json 里的 basedOn 再部署")
				}
				if made && outcomeUnknown(err) {
					return fmt.Errorf("%w\n不确定建好了没有：先用 hb judge mine 看一眼，直接再部署可能会多建一个", judgeError(err))
				}
				return judgeError(err)
			}
			shown := renderJudgeCheck(cmd.OutOrStdout(), res)
			if made && res.Judge != nil {
				m.ID = res.Judge.ID
				if err := writeManifest(dir, m); err != nil {
					return fmt.Errorf("判定器建好了，但编号没写进 judge.json（%w）：自己加上 \"id\": %q，不然下次会再建一个", err, sanitizeText(m.ID, 40))
				}
			}
			return shown
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "新建时的名字，最多 20 个字（默认用 judge.json 里的）")
	cmd.Flags().StringVar(&desc, "desc", "", "新建时的说明，最多 60 个字（默认用 judge.json 里的）")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "判定器在广场里时也不再询问")
	return cmd
}

// outcomeUnknown is whether a write may have been done although it failed:
// the site did not answer, or broke while it did.
func outcomeUnknown(err error) bool {
	var limited *httpx.RateLimitedError
	if errors.As(err, &limited) {
		return false
	}
	var ae *lafish.APIError
	return !errors.As(err, &ae) || ae.Status >= 500
}

func newJudgeTryCmd() *cobra.Command {
	var version, total int
	var input, params string
	cmd := &cobra.Command{
		Use:   "try [判定器]",
		Short: "拿部署好的一版试一次，不花钱",
		Long: `假装有人在红包里提交了一次，看判定器怎么答。不花钱，也不留记录。

不写判定器时，用当前目录 judge.json 里的编号，参数默认用当前目录 tests.json 的 params。
参数里的金额和 --total 都是「分」。`,
		Example: "  hb judge try --input \"hello world\"\n  hb judge try <编号> --input 8 --params '{\"answer\":\"8\",\"reward\":100}'",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			input = strings.TrimSpace(input)
			if input == "" {
				return errors.New("用 --input 写要提交的内容")
			}
			if total < 1 {
				return errors.New("--total 至少是 1 分")
			}
			if cmd.Flags().Changed("version") && version < 1 {
				return errors.New("--version 从 1 开始")
			}
			id, values, err := tryTarget(args, params)
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			ls, err := judgeSession(ctx, false)
			if err != nil {
				return err
			}
			if version == 0 {
				if version, err = usableVersion(ctx, ls, id); err != nil {
					return judgeError(err)
				}
			}
			res, err := ls.lf.TryJudge(ctx, ls.s, id, version, lafish.JudgeTryInput{
				Params: values, Hongbao: lafish.JudgeTryHongbao{Title: "试一试", Total: total}, Input: input,
			})
			if err != nil {
				return judgeError(err)
			}
			out := cmd.OutOrStdout()
			if flagJSON {
				if err := json.NewEncoder(out).Encode(res); err != nil {
					return err
				}
			}
			if res.Failure != "" {
				return fmt.Errorf("判定器没答上来（%s）：%s", sanitizeText(res.Failure, 40), sanitizeText(res.Detail, 300))
			}
			if !flagJSON {
				fmt.Fprintf(out, "第 %d 版：%s\n", version, describeTry(res))
			}
			return nil
		},
	}
	cmd.Flags().IntVar(&version, "version", 0, "第几版（默认最新能用的）")
	cmd.Flags().StringVar(&input, "input", "", "提交的内容（必填）")
	cmd.Flags().StringVar(&params, "params", "", "参数，一个 JSON 对象")
	cmd.Flags().IntVar(&total, "total", 1000, "假装红包总共有多少分")
	return cmd
}

// tryTarget is which 判定器 to try and its params: as given, else from the
// 判定器 in this directory.
func tryTarget(args []string, params string) (string, map[string]any, error) {
	values := map[string]any{}
	if params != "" {
		if err := json.Unmarshal([]byte(params), &values); err != nil || values == nil {
			return "", nil, errors.New("--params 要是一个 JSON 对象")
		}
	}
	if len(args) == 1 {
		id, err := parseJudgeID(args[0])
		return id, values, err
	}
	m, err := readManifest(".")
	if err != nil {
		return "", nil, err
	}
	if m.ID == "" {
		return "", nil, errors.New("当前目录的 judge.json 里没有编号：先 hb judge deploy，或者写上要试哪个判定器")
	}
	id, err := parseJudgeID(m.ID)
	if err != nil {
		return "", nil, fmt.Errorf("judge.json 的 id 不对：%w", err)
	}
	if params == "" {
		b, err := os.ReadFile("tests.json")
		if err != nil {
			return "", nil, fmt.Errorf("读不到 tests.json 里的参数，可以用 --params 写：%w", err)
		}
		var t struct {
			Params map[string]any `json:"params"`
		}
		if err := json.Unmarshal(b, &t); err != nil {
			return "", nil, fmt.Errorf("tests.json 不是合法的 JSON：%w", err)
		}
		if t.Params != nil {
			values = t.Params
		}
	}
	return id, values, nil
}

// usableVersion is the newest version a 红包 could open with: of one's own,
// or the one others may use.
func usableVersion(ctx context.Context, ls lafishSession, id string) (int, error) {
	my, err := ls.lf.GetMyJudge(ctx, ls.s, id)
	if err == nil {
		if my.Usable == nil {
			return 0, errors.New("还没有测试全过的版本")
		}
		return my.Usable.N, nil
	}
	if !judgeNotFound(err) {
		return 0, err
	}
	page, err := ls.lf.GetJudgePage(ctx, ls.s, id)
	if err != nil {
		return 0, err
	}
	if page.Version == nil {
		return 0, errors.New("这个判定器现在没有别人能用的版本")
	}
	return page.Version.N, nil
}

func describeTry(r lafish.JudgeTry) string {
	fen := func(n int) string { return fmt.Sprintf("%d.%02d", n/100, n%100) }
	var parts []string
	switch {
	case r.Judged:
		if r.Added < 0 {
			parts = append(parts, "减 "+fen(-r.Added))
		} else {
			parts = append(parts, "加 "+fen(r.Added))
		}
		if r.Settled {
			parts = append(parts, "结清")
		} else {
			parts = append(parts, "没有结清")
		}
	case r.OK != nil && *r.OK:
		parts = append(parts, "领到 "+fen(r.Amount))
	default:
		parts = append(parts, "没领到")
	}
	if m := sanitizeText(r.Message, 200); m != "" {
		parts = append(parts, "「"+m+"」")
	}
	return strings.Join(parts, " · ")
}

func showMyJudge(cmd *cobra.Command, j lafish.MyJudgeDetail, done string) error {
	out := cmd.OutOrStdout()
	if flagJSON {
		return json.NewEncoder(out).Encode(j)
	}
	fmt.Fprintf(out, "%s 「%s」%s\n", ui.For(out).Mark(true), sanitizeText(j.Name, 40), done)
	return nil
}

func newJudgeWithdrawCmd() *cobra.Command {
	var version int
	var yes bool
	cmd := &cobra.Command{
		Use:   "withdraw <判定器>",
		Short: "撤回最新的、还没开过红包的一版",
		Long: `撤回判定器最新的一版。只有测试过了、还没开过红包的能撤回，而且只能退一步；
撤回以后不能恢复，同样的代码也不能再部署。`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := parseJudgeID(args[0])
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			ls, err := judgeSession(ctx, false)
			if err != nil {
				return err
			}
			my, err := ls.lf.GetMyJudge(ctx, ls.s, id)
			if err != nil {
				return judgeError(err)
			}
			if my.Withdrawable == nil {
				return errors.New("现在没有能撤回的版本：只能撤回测试过了、还没开过红包的最新一版")
			}
			n := *my.Withdrawable
			if cmd.Flags().Changed("version") && version != n {
				return fmt.Errorf("第 %d 版不能撤回，现在能撤回的是第 %d 版", version, n)
			}
			if err := confirmAs(fmt.Sprintf("撤回「%s」第 %d 版？撤回以后不能恢复", oneLine(my.Name), n), "撤回", "没有撤回", yes); err != nil {
				return err
			}
			after, err := ls.lf.WithdrawMyJudgeVersion(ctx, ls.s, id, n)
			if err != nil {
				return judgeError(err)
			}
			return showMyJudge(cmd, after, fmt.Sprintf("第 %d 版已撤回", n))
		},
	}
	cmd.Flags().IntVar(&version, "version", 0, "核对要撤回的是第几版（默认就是能撤回的那一版）")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "不再询问")
	return cmd
}

func newJudgeListingCmd() *cobra.Command {
	var listed, featurable, yes bool
	cmd := &cobra.Command{
		Use:   "listing <判定器>",
		Short: "加入或退出判定器广场（要 cookie 登录）",
		Long: `加入或退出判定器广场，以及让不让站长选进精选。没写的那一项保持原样。

加入广场会把代码一直公开，退出广场也收不回来。`,
		Example: "  hb judge listing <编号> --listed\n  hb judge listing <编号> --listed=false",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := parseJudgeID(args[0])
			if err != nil {
				return err
			}
			if !cmd.Flags().Changed("listed") && !cmd.Flags().Changed("featurable") {
				return errors.New("要改什么：--listed（加入广场）、--listed=false（退出），或者 --featurable")
			}
			ctx := cmd.Context()
			ls, err := judgeSession(ctx, true)
			if err != nil {
				return err
			}
			my, err := ls.lf.GetMyJudge(ctx, ls.s, id)
			if err != nil {
				return judgeError(err)
			}
			if !cmd.Flags().Changed("listed") {
				listed = my.Listed
			}
			if !cmd.Flags().Changed("featurable") {
				featurable = my.Featurable
			}
			if listed && !my.Listed {
				if err := confirmAs(fmt.Sprintf("把「%s」加入判定器广场？代码会一直公开，以后收不回来", oneLine(my.Name)), "加入", "没有加入", yes); err != nil {
					return err
				}
			}
			after, err := ls.lf.SetMyJudgeListing(ctx, ls.s, id, listed, featurable)
			if err != nil {
				return judgeError(err)
			}
			state := "不在广场里"
			if after.Listed {
				state = "在广场里"
			}
			if after.Featurable {
				state += "，站长可以选进精选"
			} else {
				state += "，不让站长选进精选"
			}
			return showMyJudge(cmd, after, state)
		},
	}
	cmd.Flags().BoolVar(&listed, "listed", false, "加入广场（--listed=false 退出）")
	cmd.Flags().BoolVar(&featurable, "featurable", false, "让站长可以选进精选（--featurable=false 不让）")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "不再询问")
	return cmd
}

func newJudgeNoticeCmd() *cobra.Command {
	var text string
	var outdated bool
	cmd := &cobra.Command{
		Use:   "notice <判定器>",
		Short: "改公告，或标记过时（要 cookie 登录）",
		Long:  "改判定器的公告，或者标记它过时了。没写的那一项保持原样。",
		Example: "  hb judge notice <编号> --text \"下周改规则\"\n" +
			"  hb judge notice <编号> --text \"\"     去掉公告\n" +
			"  hb judge notice <编号> --outdated",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := parseJudgeID(args[0])
			if err != nil {
				return err
			}
			if !cmd.Flags().Changed("text") && !cmd.Flags().Changed("outdated") {
				return errors.New("要改什么：--text（公告）或 --outdated（过时）")
			}
			ctx := cmd.Context()
			ls, err := judgeSession(ctx, true)
			if err != nil {
				return err
			}
			my, err := ls.lf.GetMyJudge(ctx, ls.s, id)
			if err != nil {
				return judgeError(err)
			}
			if !cmd.Flags().Changed("text") && my.Notice != nil {
				text = my.Notice.Text
			}
			if !cmd.Flags().Changed("outdated") {
				outdated = my.Outdated
			}
			after, err := ls.lf.SetMyJudgeNotice(ctx, ls.s, id, text, outdated)
			if err != nil {
				return judgeError(err)
			}
			state := "没有公告"
			if after.Notice != nil {
				state = "公告：" + sanitizeText(after.Notice.Text, 200)
			}
			if after.Outdated {
				state += "（标记了过时）"
			}
			return showMyJudge(cmd, after, state)
		},
	}
	cmd.Flags().StringVar(&text, "text", "", "公告，最多 200 个字；写空的就是去掉")
	cmd.Flags().BoolVar(&outdated, "outdated", false, "标记过时（--outdated=false 取消）")
	return cmd
}
