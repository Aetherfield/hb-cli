// Package notify shows a desktop notification with what the computer already
// has (a WinRT toast on Windows, terminal-notifier or osascript on macOS, the
// session bus on Linux), and pushes to a phone through ntfy or Bark.
//
// The text is other people's (packet titles), so it is always handed over as
// data, never as part of a script.
package notify

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os/exec"
	"strings"
	"time"
)

// Message is one notification. Title and Body start with hb's own words, not
// with a packet's title: some tools read the first character specially. Link
// opens when it is clicked, where the system can.
type Message struct {
	Title string
	Body  string
	Link  string
}

// ErrUnavailable: this computer has no way hb knows to show one.
var ErrUnavailable = errors.New("这台电脑上没有 hb 能用的系统通知")

// timeout is for one notification: a hung helper must not pile up.
const timeout = 15 * time.Second

// Send shows m on this computer. It returns once the system has taken it,
// which does not mean the person saw it: 勿扰模式 and the system's settings can
// still hide it.
func Send(ctx context.Context, m Message) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	m.Link = webLink(m.Link)
	return show(ctx, m)
}

// Available reports whether Send can work here, without showing anything.
func Available(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return check(ctx)
}

// webLink is link, escaped, if it is a web address; otherwise nothing: a click
// must not start some other program.
func webLink(link string) string {
	u, err := url.Parse(link)
	if err != nil || u.Host == "" || u.Scheme != "https" && u.Scheme != "http" {
		return ""
	}
	return u.String()
}

// run starts a helper and turns its first line of output into the error.
func run(ctx context.Context, cmd *exec.Cmd) error {
	out, err := cmd.CombinedOutput()
	if err == nil {
		return nil
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if line, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n"); line != "" {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(line))
	}
	return err
}
