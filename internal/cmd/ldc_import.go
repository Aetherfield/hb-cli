package cmd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"hb/internal/ldc"
	"hb/internal/ui"
)

const (
	importSize = 256 << 10
	importMax  = 100 // each one is a request to Credit
)

// importRow is one application in an import file.
type importRow struct {
	line                             int
	alias, clientID, secret, ownerID string
	owner                            string // username, or ""
}

// parseImport reads the file whole. What is wrong is said by line number, and
// never by quoting the line: a secret in the wrong column must not be shown.
func parseImport(raw []byte) ([]importRow, error) {
	raw = bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf"))
	if !utf8.Valid(raw) || bytes.IndexByte(raw, 0) >= 0 {
		return nil, errors.New("文件要存成 UTF-8 编码的纯文本")
	}
	var rows []importRow
	var bad []error
	aliases, ids := map[string]int{}, map[string]int{}
	for i, text := range strings.Split(string(raw), "\n") {
		n := i + 1
		text = strings.TrimSpace(text)
		if text == "" || strings.HasPrefix(text, "#") {
			continue
		}
		var f []string
		if strings.Contains(text, ",") {
			for _, s := range strings.Split(text, ",") {
				f = append(f, strings.TrimSpace(s))
			}
		} else {
			f = strings.Fields(text)
		}
		wrong := func(format string, a ...any) {
			bad = append(bad, fmt.Errorf("第 %d 行：%s", n, fmt.Sprintf(format, a...)))
		}
		if len(f) < 3 || len(f) > 5 {
			wrong("要有 3 到 5 项：别名, Client ID, Secret[, 主人用户名[, 主人数字 ID]]")
			continue
		}
		f = append(f, "", "")
		r := importRow{line: n, alias: f[0], clientID: f[1], secret: f[2], owner: f[3], ownerID: f[4]}
		switch {
		case !ldc.ValidAlias(r.alias):
			wrong("别名只能用文字、数字、- 和 _，最多 32 个字")
			continue
		case !ldc.ValidClientID(r.clientID):
			wrong("Client ID 写得不对")
			continue
		case r.secret == "":
			wrong("Secret 是空的")
			continue
		case r.owner == "" && r.ownerID != "":
			wrong("有主人的数字 ID，没有用户名")
			continue
		case r.ownerID != "" && !ldc.ValidUserID(r.ownerID):
			wrong("主人的数字 ID 写得不对")
			continue
		}
		if r.owner != "" {
			name, err := parseUsername(r.owner)
			if err != nil {
				wrong("主人的用户名写得不对")
				continue
			}
			r.owner = name
		}
		if m, ok := aliases[r.alias]; ok {
			wrong("别名和第 %d 行一样", m)
			continue
		}
		if m, ok := ids[r.clientID]; ok {
			wrong("Client ID 和第 %d 行一样", m)
			continue
		}
		aliases[r.alias], ids[r.clientID] = n, n
		rows = append(rows, r)
	}
	if len(bad) > 0 {
		return nil, errors.Join(bad...)
	}
	if len(rows) == 0 {
		return nil, errors.New("文件里没有应用")
	}
	if len(rows) > importMax {
		return nil, fmt.Errorf("一次最多导入 %d 个，文件里有 %d 个", importMax, len(rows))
	}
	return rows, nil
}

func readImport(cmd *cobra.Command, path string) ([]byte, error) {
	in := cmd.InOrStdin()
	if path != "-" {
		f, err := os.Open(path)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		in = f
	}
	raw, err := io.ReadAll(io.LimitReader(in, importSize+1))
	if err == nil && len(raw) > importSize {
		err = errors.New("文件太大了")
	}
	return raw, err
}

func newLDCImportCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "import <文件>",
		Short: "从文件一次保存好几个应用",
		Long: "从文件一次保存好几个集市应用，一行一个，用逗号、空格或 Tab 隔开：\n\n" +
			"  别名, Client ID, Secret[, 主人用户名[, 主人数字 ID]]\n\n" +
			"空行和 # 开头的行不管。文件存成 UTF-8；写 - 就从标准输入读。一次最多 100 个。\n\n" +
			"先检查整个文件，有一行写得不对就一个都不保存。然后逐个向 Credit 核对（不动钱），\n" +
			"对的保存，不对的说明原因，不影响其他的。已经存过的同一个应用换成新的 Secret，所以改好以后可以再导入一次。\n\n" +
			"文件里的 Secret 没有加密，拿到它就能花主人的 LDC：导入完就删掉，别放进 git 或网盘。hb 不会替你删。",
		Example: "  hb ldc import apps.txt\n  hb ldc import - < apps.txt",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			raw, err := readImport(cmd, args[0])
			if err != nil {
				return err
			}
			rows, err := parseImport(raw)
			if err != nil {
				return fmt.Errorf("没有保存任何应用：\n%w", err)
			}
			b, err := ldc.Open()
			if err != nil {
				return err
			}
			var bad []error
			for _, r := range rows {
				if err := b.Conflict(ldc.App{Alias: r.alias, ClientID: r.clientID}); err != nil {
					bad = append(bad, fmt.Errorf("第 %d 行：%w", r.line, err))
				}
			}
			if len(bad) > 0 {
				return fmt.Errorf("没有保存任何应用：\n%w", errors.Join(bad...))
			}
			return importApps(cmd, b, rows, args[0] != "-")
		},
	}
}

func importApps(cmd *cobra.Command, b *ldc.Book, rows []importRow, fromFile bool) error {
	type failure struct {
		Line  int    `json:"line"`
		Alias string `json:"alias"`
		Error string `json:"error"`
	}
	saved, failed := []ldc.App{}, []failure{}
	out := cmd.OutOrStdout()
	u := ui.For(out)
	for _, r := range rows {
		app, err := importOne(cmd, b, r)
		if cmd.Context().Err() != nil && err != nil {
			err = errors.New("已中断")
		}
		if err != nil {
			failed = append(failed, failure{r.line, r.alias, err.Error()})
		} else {
			saved = append(saved, app)
		}
		if flagJSON {
			continue
		}
		if err != nil {
			fmt.Fprintf(out, "%s %s  没有保存（第 %d 行）：%s\n", u.Mark(false), u.Accent(ui.Pad(r.alias, 16)), r.line, err)
			continue
		}
		whose := ""
		if app.Owner != nil {
			whose = "  @" + ldc.Clean(app.Owner.Username)
		}
		fmt.Fprintf(out, "%s %s  %s%s\n", u.Mark(true), u.Accent(ui.Pad(r.alias, 16)), u.Dim(r.clientID), whose)
	}
	if len(saved) > 0 {
		warnPlainSecret(cmd)
	}
	if fromFile {
		w := cmd.ErrOrStderr()
		fmt.Fprintln(w, ui.For(w).Warn("文件里的 Secret 没有加密，用完请删掉它。"))
	}
	if flagJSON {
		if err := printJSON(out, map[string]any{"saved": saved, "failed": failed}); err != nil {
			return err
		}
	}
	if len(failed) > 0 {
		return fmt.Errorf("保存了 %d 个，%d 个没有保存", len(saved), len(failed))
	}
	if !flagJSON {
		fmt.Fprintf(out, "保存了 %d 个应用\n", len(saved))
	}
	return nil
}

// importOne checks one application with Credit, and then keeps it.
func importOne(cmd *cobra.Command, b *ldc.Book, r importRow) (ldc.App, error) {
	ctx := cmd.Context()
	if err := ctx.Err(); err != nil {
		return ldc.App{}, err
	}
	app := ldc.App{Alias: r.alias, ClientID: r.clientID}
	if err := checkApp(ctx, b, r.clientID, r.secret); err != nil {
		return app, err
	}
	if r.owner != "" {
		p, err := findPayee(cmd, b, r.owner, r.ownerID)
		if err != nil {
			return app, fmt.Errorf("主人没查清：%w", err)
		}
		app.Owner = &p.Contact
	}
	return app, b.SaveApp(app, r.secret)
}

// checkApp asks Credit whether the two belong together. It moves no money.
func checkApp(ctx context.Context, b *ldc.Book, clientID, secret string) error {
	return ldc.NewClient(b.Site, clientID, secret).Check(ctx)
}
