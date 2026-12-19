package notify

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

const osascript = "/usr/bin/osascript"

func check(context.Context) error {
	if _, err := exec.LookPath("terminal-notifier"); err == nil {
		return nil
	}
	if _, err := os.Stat(osascript); err != nil {
		return fmt.Errorf("%w（找不到 %s）", ErrUnavailable, osascript)
	}
	return nil
}

// show uses terminal-notifier when the person has installed it, because a
// click on its notifications can open the packet. One from osascript belongs
// to Script Editor, and a click on it opens nothing of hb's.
func show(ctx context.Context, m Message) error {
	if path, err := exec.LookPath("terminal-notifier"); err == nil {
		if run(ctx, exec.CommandContext(ctx, path, notifierArgs(m)...)) == nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		// not allowed to notify, perhaps: the system's own way may be
	}
	return run(ctx, exec.CommandContext(ctx, osascript, scriptArgs(m)...))
}

func notifierArgs(m Message) []string {
	args := []string{"-title", literal(m.Title), "-message", literal(m.Body)}
	if m.Link != "" {
		args = append(args, "-open", m.Link)
	}
	return args
}

// literal keeps terminal-notifier from reading a value as a property list,
// which it does by the first character.
func literal(s string) string {
	if s != "" && strings.ContainsRune(`[({"<\`, rune(s[0])) {
		return `\` + s
	}
	return s
}

// scriptArgs passes the texts as arguments of a fixed script.
func scriptArgs(m Message) []string {
	return []string{
		"-e", "on run argv",
		"-e", "display notification (item 2 of argv) with title (item 1 of argv)",
		"-e", "end run",
		"--", m.Title, m.Body,
	}
}
