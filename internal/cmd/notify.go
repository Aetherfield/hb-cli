package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"hb/internal/auth"
	"hb/internal/notify"
	"hb/internal/ui"
)

// Where hb watch --notify sends to: this computer, and the push services the
// person added.

const desktopOutlet = "系统通知"

func newNotifyCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "notify",
		Short: "把 hb watch 的通知推到手机（ntfy、Bark）",
		Long: "hb watch --notify 除了在这台电脑上弹通知，还会推到这里加的 ntfy 和 Bark，每种存一个。\n\n" +
			"推送会经过对应的服务器：红包标题、发红包的人和红包链接它都看得到。\n" +
			"ntfy.sh 的主题默认没有密码，知道主题名的人都能看、能发，起个别人猜不到的。\n" +
			"地址和令牌当密钥存在系统钥匙串里，列出来时只显示服务器。",
	}
	cmd.AddCommand(newNotifyAddCmd(), newNotifyListCmd(), newNotifyRemoveCmd(), newNotifyTestCmd())
	return cmd
}

func testMessage() notify.Message {
	return notify.Message{Title: "hb · 测试通知", Body: "看得到这条，hb watch --notify 就能用"}
}

// secretInput is standard input, or what is typed unseen.
func secretInput(cmd *cobra.Command, stdin bool, title, desc string) (string, error) {
	if !stdin {
		v, err := inputText(title, desc, true)
		if errors.Is(err, ErrNotInteractive) {
			err = errors.New("不是交互终端：用 --secret-stdin 从标准输入给地址")
		}
		return strings.TrimSpace(v), err
	}
	b, err := io.ReadAll(io.LimitReader(cmd.InOrStdin(), 8<<10))
	return strings.TrimSpace(string(b)), err
}

func newNotifyAddCmd() *cobra.Command {
	var stdin, token bool
	cmd := &cobra.Command{
		Use:   "add <ntfy|bark>",
		Short: "加一个推送，已有的换成新的",
		Long: "加一个推送。地址照 App 里显示的填：\n\n" +
			"  ntfy  https://ntfy.sh/你的主题\n" +
			"  bark  https://api.day.app/你的key\n\n" +
			"自己架的服务器也行；http 只能用在本机和内网地址上。\n" +
			"保存前先推一条测试，服务器收下了才保存。ntfy 的主题要访问令牌时加 --token；\n" +
			"从标准输入给的话，第一行是地址，第二行是令牌。",
		Example: "  hb notify add ntfy\n  hb notify add bark --secret-stdin < bark.txt",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			kind := args[0]
			if kind != notify.Ntfy && kind != notify.Bark {
				return fmt.Errorf("只支持 %s 和 %s", notify.Ntfy, notify.Bark)
			}
			if token && kind == notify.Bark {
				return errors.New("Bark 不用访问令牌")
			}
			address, err := secretInput(cmd, stdin, kind+" 的地址", "输入时不显示。红包标题、发红包的人和链接会经过这个服务器")
			if err != nil {
				return err
			}
			var access string
			if stdin {
				address, access, _ = strings.Cut(address, "\n")
				access = strings.TrimSpace(access)
			} else if token {
				if access, err = secretInput(cmd, false, "ntfy 的访问令牌", "输入时不显示"); err != nil {
					return err
				}
			}
			if token && access == "" {
				return errors.New("没有给访问令牌")
			}
			c, err := notify.NewChannel(kind, address, access)
			if err != nil {
				return err
			}
			if err := c.Push(cmd.Context(), testMessage()); err != nil {
				return fmt.Errorf("没有保存：%w", err)
			}
			if err := notify.Save(c); err != nil {
				return err
			}
			if auth.LastBackend() == auth.BackendFile {
				path, _ := auth.FallbackPath()
				w := cmd.ErrOrStderr()
				fmt.Fprintln(w, ui.For(w).Warn("没有可用的系统钥匙串，地址存进了 "+path+"，没有加密；拿到它就能往这里推。"))
			}
			out := cmd.OutOrStdout()
			if flagJSON {
				return printJSON(out, c)
			}
			fmt.Fprintf(out, "%s 已保存 %s（%s），推了一条测试，看看手机收到没有\n", ui.For(out).Mark(true), kind, c.Host)
			return nil
		},
	}
	cmd.Flags().BoolVar(&stdin, "secret-stdin", false, "从标准输入读地址，不再询问")
	cmd.Flags().BoolVar(&token, "token", false, "ntfy 的主题要访问令牌")
	return cmd
}

func newNotifyListCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "列出加过的推送",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			list, err := notify.Saved()
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if flagJSON {
				return printJSON(out, append([]notify.Channel{}, list...))
			}
			if len(list) == 0 {
				fmt.Fprintln(out, "还没有加推送：hb notify add ntfy，或 hb notify add bark")
			}
			u := ui.For(out)
			for _, c := range list {
				fmt.Fprintf(out, "%s  %s\n", u.Accent(ui.Pad(c.Kind, 6)), u.Dim(sanitizeText(c.Host, 100)))
			}
			return nil
		},
	}
}

func newNotifyRemoveCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "remove <ntfy|bark>",
		Short: "删掉一个推送和它的地址",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := notify.Remove(args[0]); err != nil {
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

// outlet is one place notifications go to.
type outlet struct {
	name string
	send func(context.Context, notify.Message) error
}

// outlets are this computer, where it can show one, and every saved channel.
// The error says what is missing; the rest still work.
func outlets(ctx context.Context) ([]outlet, error) {
	var out []outlet
	desktop := notify.Available(ctx)
	if desktop == nil {
		out = append(out, outlet{desktopOutlet, notify.Send})
	}
	channels, err := notify.Channels()
	for _, c := range channels {
		out = append(out, outlet{c.Kind, c.Push})
	}
	if len(channels) > 0 {
		desktop = nil // a server without a desktop is a usual place for hb watch
	}
	return out, errors.Join(desktop, err)
}

func newNotifyTestCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "test",
		Short: "每个通知渠道各发一条测试",
		Long:  "在这台电脑上弹一条，再给加过的推送各推一条。\n这里只知道系统或服务器收下了；勿扰模式、通知设置还是可能让你看不到。",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			list, missing := outlets(cmd.Context())
			type result struct {
				Name  string `json:"name"`
				OK    bool   `json:"ok"`
				Error string `json:"error,omitempty"`
			}
			results := []result{}
			failed := false
			for _, o := range list {
				r := result{Name: o.name, OK: true}
				if o.name == desktopOutlet {
					r.Name = "desktop"
				}
				if err := o.send(cmd.Context(), testMessage()); err != nil {
					r.OK, r.Error, failed = false, sanitizeText(err.Error(), 200), true
				}
				results = append(results, r)
			}
			out := cmd.OutOrStdout()
			if flagJSON {
				if err := printJSON(out, results); err != nil {
					return err
				}
			} else {
				for i, r := range results {
					line := "发出去了"
					if !r.OK {
						line = r.Error
					}
					fmt.Fprintf(out, "%s %s：%s\n", ui.For(out).Mark(r.OK), list[i].name, line)
				}
			}
			if missing != nil {
				return missing
			}
			if failed {
				return errors.New("有通知没发出去")
			}
			return nil
		},
	}
}
