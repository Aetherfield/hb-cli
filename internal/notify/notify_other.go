//go:build !windows && !darwin

package notify

import (
	"context"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"sync"

	"github.com/godbus/dbus/v5"
)

// The desktop's notification service, spoken to directly:
// https://specifications.freedesktop.org/notification-spec/latest/
const (
	busName  = "org.freedesktop.Notifications"
	busPath  = "/org/freedesktop/Notifications"
	maxLinks = 200 // how many notifications a click can still open
)

// desktop is the one connection of this process. Clicks come back on it, so a
// link opens only while hb is running.
var desktop struct {
	sync.Mutex
	conn  *dbus.Conn
	caps  []string
	links map[uint32]string
	order []uint32
}

// openLink opens a web address the way the desktop does; tests replace it.
var openLink = func(link string) {
	cmd := exec.Command("xdg-open", link)
	if cmd.Start() == nil {
		go func() { _ = cmd.Wait() }()
	}
}

func check(ctx context.Context) error {
	desktop.Lock()
	defer desktop.Unlock()
	return connect(ctx)
}

// connect is called with desktop locked. It never starts a bus of its own.
func connect(ctx context.Context) error {
	if desktop.conn != nil && desktop.conn.Connected() {
		return nil
	}
	conn, err := dbus.SessionBusPrivateNoAutoStartup()
	if err != nil {
		return fmt.Errorf("%w（连不上桌面的 D-Bus）", ErrUnavailable)
	}
	fail := func(err error) error {
		conn.Close()
		return fmt.Errorf("%w（%w）", ErrUnavailable, err)
	}
	if err := conn.Auth(nil); err != nil {
		return fail(err)
	}
	if err := conn.Hello(); err != nil {
		return fail(err)
	}
	var caps []string
	if err := conn.Object(busName, busPath).CallWithContext(ctx, busName+".GetCapabilities", 0).Store(&caps); err != nil {
		return fail(err)
	}
	if err := conn.AddMatchSignalContext(ctx, dbus.WithMatchInterface(busName), dbus.WithMatchObjectPath(busPath)); err != nil {
		return fail(err)
	}
	signals := make(chan *dbus.Signal, 16)
	conn.Signal(signals)
	desktop.conn, desktop.caps, desktop.links, desktop.order = conn, caps, map[uint32]string{}, nil
	go clicks(signals)
	return nil
}

func clicks(signals <-chan *dbus.Signal) {
	for s := range signals { // closed with the connection
		if s.Name != busName+".ActionInvoked" || len(s.Body) < 2 {
			continue
		}
		id, _ := s.Body[0].(uint32)
		action, _ := s.Body[1].(string)
		desktop.Lock()
		link := desktop.links[id]
		delete(desktop.links, id)
		desktop.Unlock()
		if link != "" && action == "default" {
			openLink(link)
		}
	}
}

// Where a body may hold markup, other people's text must not be read as it.
var plain = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")

func show(ctx context.Context, m Message) error {
	desktop.Lock()
	defer desktop.Unlock()
	if err := connect(ctx); err != nil {
		return err
	}
	var actions []string
	if m.Link != "" {
		if slices.Contains(desktop.caps, "actions") {
			actions = []string{"default", "打开"} // default: a click anywhere on it
		} else {
			m.Body += "\n" + m.Link
		}
	}
	if slices.Contains(desktop.caps, "body-markup") {
		m.Body = plain.Replace(m.Body)
	}
	var id uint32
	err := desktop.conn.Object(busName, busPath).CallWithContext(ctx, busName+".Notify", 0,
		"hb", uint32(0), "", m.Title, m.Body, actions, map[string]dbus.Variant{}, int32(-1)).Store(&id)
	if err != nil {
		return err
	}
	if len(actions) > 0 {
		desktop.links[id] = m.Link
		desktop.order = append(desktop.order, id)
		if len(desktop.order) > maxLinks {
			delete(desktop.links, desktop.order[0])
			desktop.order = desktop.order[1:]
		}
	}
	return nil
}
