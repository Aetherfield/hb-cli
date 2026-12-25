package cmd

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/atotto/clipboard"
	"github.com/spf13/cobra"

	"hb/internal/provider/lafish"
	"hb/internal/share"
)

// The forms are those of the site's 分享, by its names, and a table.
var shareForms = []struct{ id, name, about string }{
	{"mini", "小程序", "社区小程序，嵌入帖子，在帖子里直接领"},
	{"link", "链接", "红包链接，代码块加一行说明，发到社区用"},
	{"password", "链接口令", "红包链接与口令，整段粘贴到输入框就能领"},
	{"image", "实况图", "红包实况图，嵌入帖子，实时更新"},
	{"url", "网页", "网页链接，一行一个（默认）"},
	{"url-password", "网页口令", "网页链接与口令，链接下面写着口令"},
	{"csv", "表格", "CSV 表格，Excel 能直接打开"},
}

type exportOptions struct {
	as, link, layout, only, out string
	size                        int
	passwords, drafts, copy     bool
}

func newSendExportCmd() *cobra.Command {
	var o exportOptions
	long := "把一批红包，或者指定的几个，写成能直接贴出去的内容，和网页「分享」复制出来的一样：\n"
	for _, f := range shareForms {
		long += "  " + f.name + "（" + f.id + "）  " + f.about + "\n"
	}
	cmd := &cobra.Command{
		Use:   "export <批次号|红包>...",
		Short: "把红包导出成链接、小程序、实况图或表格",
		Long: long + "\n默认写到屏幕上；--copy 放进剪贴板，--out 写进文件。\n" +
			"好几张实况图默认排成网格（[grid]），--layout carousel 换成画廊。\n" +
			"批次里没开放的默认跳过，--drafts 也带上：草稿的链接别人能看，开放以后才能领，可以用来预告。\n\n" +
			"带口令的两种要用发红包的账号、cookie 登录；一个红包有好几个口令时写第一个，没有口令的只写链接。贴出去，口令就公开了。",
		Example: "  hb send export 261221-1a2b3c --as 实况图 --copy\n" +
			"  hb send export 261221-1a2b3c --as 实况图 --size 420 --link post --only 1-20\n" +
			"  hb send export <红包> <红包> --as 小程序\n" +
			"  hb send export 261221-1a2b3c --as 表格 --passwords --out 红包.csv",
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error { return exportSend(cmd, args, o) },
	}
	f := cmd.Flags()
	f.StringVar(&o.as, "as", "url", "格式：小程序 | 链接 | 链接口令 | 实况图 | 网页 | 网页口令 | 表格")
	f.IntVar(&o.size, "size", share.Widths[0], sendSizeUsage)
	f.StringVar(&o.link, "link", "page", "点了去哪：page 红包页 | post 社区里的红包站主贴；实况图还能写 https 地址")
	f.StringVar(&o.layout, "layout", "", "好几张实况图怎么排：grid 网格 | carousel 画廊 | none 不排")
	f.StringVar(&o.only, "only", "", "只要第几个到第几个，比如 1-20")
	f.StringVar(&o.out, "out", "", "写进文件，不覆盖已有的")
	f.BoolVar(&o.copy, "copy", false, "放进剪贴板")
	f.BoolVar(&o.passwords, "passwords", false, "表格里加一列口令")
	f.BoolVar(&o.drafts, "drafts", false, "批次里的草稿也导出")
	return cmd
}

const sendSizeUsage = "实况图多宽：300 | 360 | 420，高是宽的 4/3"

// longestPost is a little over what a post on LINUX DO is known to have held.
const longestPost = 60000

// copyText puts text in the clipboard; a test looks at it instead.
var copyText = clipboard.WriteAll

// check makes the names IDs, and refuses an option its form has no use for.
func (o *exportOptions) check(cmd *cobra.Command) error {
	i := slices.IndexFunc(shareForms, func(f struct{ id, name, about string }) bool { return o.as == f.id || o.as == f.name })
	if i < 0 {
		return fmt.Errorf("没有 %q 这种格式，hb send export --help 有全部的", o.as)
	}
	o.as = shareForms[i].id
	image := o.as == "image"
	for flag, takes := range map[string]bool{
		"size": image, "layout": image, "passwords": o.as == "csv",
		"link": image || o.as == "link" || o.as == "password",
	} {
		if cmd.Flags().Changed(flag) && !takes {
			return fmt.Errorf("--%s 不能用在「%s」上", flag, shareForms[i].name)
		}
	}
	if !slices.Contains(share.Widths, o.size) {
		return errors.New("--size 只能是 300、360 或 420")
	}
	if !slices.Contains([]string{"", "grid", "carousel", "none"}, o.layout) {
		return errors.New("--layout 只能是 grid、carousel 或 none")
	}
	if o.link != "page" && o.link != "post" {
		if u, err := url.Parse(o.link); !image || err != nil || u.Scheme != "https" || u.Host == "" {
			return errors.New("--link 只能是 page 或 post；实况图还可以写 https:// 开头的地址")
		}
	}
	if o.copy && o.out != "" {
		return errors.New("--copy 和 --out 选一个")
	}
	return nil
}

func exportSend(cmd *cobra.Command, args []string, o exportOptions) error {
	if err := o.check(cmd); err != nil {
		return err
	}
	ids, skipped, err := exportIDs(args, o.drafts)
	if err != nil {
		return err
	}
	if ids, err = pickOnly(ids, o.only); err != nil {
		return err
	}
	if len(ids) == 0 {
		return errors.New("还没有开放的红包；草稿也要的话加 --drafts")
	}

	ps := make([]share.Packet, len(ids))
	secret := map[string][]string{}
	if o.as == "url" { // needs nothing from the site
		for i, id := range ids {
			ps[i].ID = id.packet
		}
	} else if err := o.read(cmd, ids, ps, secret); err != nil {
		return err
	}

	text, err := o.write(ps, secret)
	if err != nil {
		return err
	}
	return o.deliver(cmd, text, len(ps), skipped)
}

// pickOnly keeps the packets --only names, by their place from 1.
func pickOnly[T any](ids []T, only string) ([]T, error) {
	if only == "" {
		return ids, nil
	}
	a, b, both := strings.Cut(only, "-")
	if !both {
		b = a
	}
	from, err1 := strconv.Atoi(a)
	to, err2 := strconv.Atoi(b)
	if err1 != nil || err2 != nil || from < 1 || to < from {
		return nil, errors.New("--only 要写成 1-20 这样")
	}
	if from > len(ids) {
		return nil, fmt.Errorf("只有 %d 个，没有第 %d 个", len(ids), from)
	}
	return ids[from-1 : min(to, len(ids))], nil
}

// deliver puts what was written where it was asked for: the screen, a file or
// the clipboard.
func (o exportOptions) deliver(cmd *cobra.Command, text string, n, skipped int) (err error) {
	out, news := cmd.OutOrStdout(), cmd.ErrOrStderr()
	switch {
	case o.out != "":
		err = writeNew(o.out, []byte(text))
	case o.copy:
		if err = copyText(text); err != nil {
			err = fmt.Errorf("放不进剪贴板，用 --out 写进文件：%w", err)
		}
	case !flagJSON:
		_, err = fmt.Fprint(out, text)
	}
	if err != nil {
		return err
	}
	if flagJSON {
		v := map[string]any{"as": o.as, "exported": n, "skipped": skipped}
		if o.out != "" {
			v["file"] = o.out
		} else if !o.copy {
			v["text"] = text
		}
		return printJSON(out, v)
	}
	if o.out != "" {
		fmt.Fprintf(news, "导出了 %d 个：%s\n", n, o.out)
	} else if o.copy {
		fmt.Fprintf(news, "复制了 %d 个\n", n)
	}
	if skipped > 0 {
		fmt.Fprintf(news, "%d 个还没开放，没有导出\n", skipped)
	}
	if long := utf8.RuneCountInString(text); o.as != "csv" && long > longestPost {
		fmt.Fprintf(news, "一共 %d 个字符。论坛一层楼发成过约 5.5 万字符（100 张实况图），更长的没试过，发不出去就用 --only 分几次\n", long)
	}
	return nil
}

// exportReads is how many packets are read at once.
const exportReads = 4

// read fills ps, and the 口令 where the form has them. An image says of a
// packet only who sent it, which is one person in a batch: one read is enough.
func (o exportOptions) read(cmd *cobra.Command, ids []exportID, ps []share.Packet, secret map[string][]string) error {
	ls, err := claimSession(cmd.Context())
	if err != nil {
		return err
	}
	first := map[string]int{} // batch -> the one of it that is read
	var todo []int
	for i, id := range ids {
		if o.as == "image" && id.batch != "" {
			if _, ok := first[id.batch]; ok {
				continue
			}
			first[id.batch] = i
		}
		todo = append(todo, i)
	}
	if len(todo) > 10 {
		fmt.Fprintf(cmd.ErrOrStderr(), "正在读 %d 个红包…\n", len(todo))
	}
	ctx, stop := context.WithCancelCause(cmd.Context())
	defer stop(nil)
	var mu sync.Mutex
	var wg sync.WaitGroup
	next := make(chan int)
	for range min(exportReads, len(todo)) {
		wg.Go(func() {
			for i := range next {
				p, pws, err := o.readOne(ctx, ls, ids[i].packet)
				if err != nil {
					stop(err) // the first one is what is said
					continue
				}
				mu.Lock()
				ps[i], secret[p.ID] = p, pws
				mu.Unlock()
			}
		})
	}
	for _, i := range todo {
		next <- i
	}
	close(next)
	wg.Wait()
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	for i, id := range ids {
		if ps[i].ID == "" {
			ps[i] = ps[first[id.batch]]
			ps[i].ID = id.packet
		}
	}
	return nil
}

func (o exportOptions) readOne(ctx context.Context, ls lafishSession, id string) (p share.Packet, pws []string, err error) {
	a, err := ls.lf.GetActivity(ctx, ls.s, id)
	if err != nil {
		return p, nil, fmt.Errorf("读不到 %s：%s", packetLink(id), sendProblem(err))
	}
	if p, err = share.Read(a.Raw); err != nil {
		return p, nil, err
	}
	if p.Participation != "password" || !o.passwords && o.as != "password" && o.as != "url-password" {
		return p, nil, nil
	}
	own, err := ls.lf.OwnPacket(ctx, ls.s, id)
	if err != nil {
		return p, nil, fmt.Errorf("「%s」读不到口令，要用发它的账号、cookie 登录：%s", oneLine(p.Title), sendProblem(err))
	}
	list, _ := own.Config["passwords"].([]any)
	for _, x := range list {
		pws = append(pws, oneLine(fmt.Sprint(x)))
	}
	return p, pws, nil
}

type exportID struct{ packet, batch string }

// exportIDs are the packets that batches and links name, in order.
func exportIDs(args []string, drafts bool) (ids []exportID, skipped int, err error) {
	for _, arg := range args {
		if !batchRe.MatchString(arg) {
			id, err := resolvePacketRef(arg)
			if err != nil {
				return nil, 0, err
			}
			ids = append(ids, exportID{packet: id})
			continue
		}
		b, err := loadBatch(arg)
		if err != nil {
			return nil, 0, err
		}
		for _, r := range b.Rows {
			switch {
			case r.State == sendOpen, drafts && r.ID != "":
				ids = append(ids, exportID{r.ID, b.ID})
			default:
				skipped++
			}
		}
	}
	return ids, skipped, nil
}

func (o exportOptions) write(ps []share.Packet, secret map[string][]string) (string, error) {
	origin, post := lafish.Origin(), o.link == "post"
	if o.as == "csv" {
		return exportTable(ps, secret, o.passwords)
	}
	var parts []string
	for _, p := range ps {
		pw := ""
		if s := secret[p.ID]; len(s) > 0 {
			pw = s[0]
		}
		var s string
		switch o.as {
		case "mini":
			s = p.Mini()
		case "link":
			s = p.Link(origin, post)
		case "password":
			if s = p.LinkPassword(pw, origin, post); pw == "" {
				s = p.Link(origin, post)
			}
		case "image":
			to := o.link
			switch to {
			case "page":
				to = p.URL(origin)
			case "post":
				to = share.ForumPost
			}
			s = p.Image(origin, to, o.size)
		case "url":
			s = p.URL(origin)
		case "url-password":
			if s = p.URLPassword(pw, origin); pw == "" {
				s = "【" + p.Title + "】\n" + p.URL(origin)
			}
		}
		parts = append(parts, s)
	}
	if o.as == "url" {
		return strings.Join(parts, "\n") + "\n", nil
	}
	if o.as == "image" && o.layout != "none" && (len(parts) > 1 || o.layout != "") {
		head := "[grid]"
		if o.layout == "carousel" {
			head = "[grid mode=carousel]"
		}
		return head + "\n" + strings.Join(parts, "\n") + "\n[/grid]\n", nil
	}
	return strings.Join(parts, "\n\n") + "\n", nil
}

func exportTable(ps []share.Packet, secret map[string][]string, passwords bool) (string, error) {
	head := []string{"标题", "总额", "来源", "份数", "链接"}
	if passwords {
		head = append(head, "口令")
	}
	rows := [][]string{head}
	for _, p := range ps {
		source, count := "LDC", ""
		if p.Funding == "balance" {
			source = "🐟"
		} else if p.Points != nil {
			source = p.Points.Name
		}
		if p.Reward.Count > 0 {
			count = strconv.Itoa(p.Reward.Count)
		}
		row := []string{oneLine(p.Title), p.Reward.TotalAmount, source, count, p.URL(lafish.Origin())}
		if passwords {
			row = append(row, strings.Join(secret[p.ID], " "))
		}
		rows = append(rows, row)
	}
	var out bytes.Buffer
	out.WriteString("\ufeff") // or Excel reads it as GBK
	err := csv.NewWriter(&out).WriteAll(rows)
	return out.String(), err
}

// writeNew writes a file only its owner reads, and never over another.
func writeNew(path string, raw []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, os.ErrExist) {
		return fmt.Errorf("%s 已经有了，换个名字", path)
	}
	if err != nil {
		return err
	}
	_, err = f.Write(raw)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}
