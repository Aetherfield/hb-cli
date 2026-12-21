package cmd

import (
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
)

func newSendExportCmd() *cobra.Command {
	var passwords bool
	cmd := &cobra.Command{
		Use:   "export <批次号> <文件>",
		Short: "把一批开放了的红包和链接导出成文件",
		Long: "把一批里已经开放的红包导出成文件，按扩展名选格式：\n" +
			"  .csv  表格，带金额、份数和链接，Excel 能直接打开\n" +
			"  .md   一行一个带标题的链接，可以直接贴到论坛\n" +
			"  .txt  一行一个链接\n" +
			"还没开放的不导出，别人打不开它们的链接。\n\n" +
			"口令默认不导出。加 --passwords 时向 lafish 读取，要用发这一批的账号登录；这样的文件发出去，口令就公开了。",
		Example: "  hb send export 261221-1a2b3c 红包.md\n  hb send export 261221-1a2b3c 红包.csv --passwords",
		Args:    cobra.ExactArgs(2),
		RunE:    func(cmd *cobra.Command, args []string) error { return exportSend(cmd, args[0], args[1], passwords) },
	}
	cmd.Flags().BoolVar(&passwords, "passwords", false, "把口令也写进文件")
	return cmd
}

var markdownRe = regexp.MustCompile("[\\\\`*_\\[\\]<>|~]")

func exportSend(cmd *cobra.Command, id, path string, withPasswords bool) error {
	b, err := loadBatch(id)
	if err != nil {
		return err
	}
	ext := strings.ToLower(filepath.Ext(path))
	if ext != ".csv" && ext != ".md" && ext != ".txt" {
		return errors.New("文件名要以 .csv、.md 或 .txt 结尾")
	}
	n := b.count(sendOpen)
	if n == 0 {
		return errors.New("这一批还没有开放的红包")
	}
	secret := map[string]string{} // by packet
	if withPasswords {
		if secret, err = b.passwords(cmd); err != nil {
			return err
		}
	}
	var out bytes.Buffer
	var sheet [][]string
	for _, r := range b.Rows {
		if r.State != sendOpen {
			continue
		}
		title, link, pw := oneLine(r.Title), packetLink(r.ID), secret[r.ID]
		switch ext {
		case ".csv":
			row := []string{title, r.Amount.String(), currencyName(r.Currency), strconv.Itoa(r.Count), link}
			if withPasswords {
				row = append(row, pw)
			}
			sheet = append(sheet, row)
		case ".md":
			fmt.Fprintf(&out, "- [%s](%s)", markdownRe.ReplaceAllString(title, `\$0`), link)
			if pw != "" {
				out.WriteString(" 口令：" + pw)
			}
			out.WriteByte('\n')
		case ".txt":
			out.WriteString(link)
			if pw != "" {
				out.WriteString(" 口令：" + pw)
			}
			out.WriteByte('\n')
		}
	}
	if ext == ".csv" {
		out.WriteString("\ufeff") // or Excel reads it as GBK
		head := []string{"标题", "总额", "来源", "份数", "链接"}
		if withPasswords {
			head = append(head, "口令")
		}
		w := csv.NewWriter(&out)
		if err := w.WriteAll(append([][]string{head}, sheet...)); err != nil {
			return err
		}
	}
	if err := writeNew(path, out.Bytes()); err != nil {
		return err
	}
	if flagJSON {
		return printJSON(cmd.OutOrStdout(), map[string]any{"batch": b.ID, "file": path, "exported": n, "skipped": len(b.Rows) - n})
	}
	fmt.Fprintf(cmd.OutOrStdout(), "导出了 %d 个：%s\n", n, path)
	if skipped := len(b.Rows) - n; skipped > 0 {
		fmt.Fprintf(cmd.OutOrStdout(), "%d 个还没开放，没有导出\n", skipped)
	}
	return nil
}

// passwords reads the 口令 of what is open back from lafish; hb keeps none.
func (b *sendBatch) passwords(cmd *cobra.Command) (map[string]string, error) {
	ls, err := openSender(cmd.Context())
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, r := range b.Rows {
		if r.State != sendOpen {
			continue
		}
		p, err := ls.lf.OwnPacket(cmd.Context(), ls.s, r.ID)
		if err != nil {
			return nil, fmt.Errorf("「%s」读不到口令（要用 @%s 登录）：%s", oneLine(r.Title), oneLine(b.Username), sendProblem(err))
		}
		var all []string
		list, _ := p.Config["passwords"].([]any)
		for _, x := range list {
			all = append(all, oneLine(fmt.Sprint(x)))
		}
		out[r.ID] = strings.Join(all, " ")
	}
	return out, nil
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
