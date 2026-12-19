//go:build !windows && !darwin

package notify

import (
	"bufio"
	"context"
	"errors"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

type notified struct {
	app, title, body string
	actions          []string
}

// service stands in for the desktop's.
type service struct {
	caps []string
	got  chan notified
}

func (s service) GetCapabilities() ([]string, *dbus.Error) { return s.caps, nil }

func (s service) Notify(app string, _ uint32, _, title, body string, actions []string, _ map[string]dbus.Variant, _ int32) (uint32, *dbus.Error) {
	s.got <- notified{app, title, body, actions}
	return 7, nil
}

// desktopBus starts a session bus of the test's own, with a service on it.
func desktopBus(t *testing.T, caps ...string) (service, *dbus.Conn) {
	t.Helper()
	path, err := exec.LookPath("dbus-daemon")
	if err != nil {
		t.Skip("no dbus-daemon here")
	}
	daemon := exec.Command(path, "--session", "--nofork", "--print-address")
	out, err := daemon.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := daemon.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = daemon.Process.Kill(); _ = daemon.Wait() })
	address, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", strings.TrimSpace(address))

	conn, err := dbus.Connect(strings.TrimSpace(address))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	s := service{caps, make(chan notified, 4)}
	if err := conn.Export(s, busPath, busName); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.RequestName(busName, dbus.NameFlagDoNotQueue); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		desktop.Lock()
		defer desktop.Unlock()
		if desktop.conn != nil {
			desktop.conn.Close()
			desktop.conn = nil
		}
	})
	return s, conn
}

func TestDesktopNotificationAndClick(t *testing.T) {
	s, conn := desktopBus(t, "actions", "body", "body-markup")
	opened := make(chan string, 4)
	old := openLink
	openLink = func(link string) { opened <- link }
	t.Cleanup(func() { openLink = old })

	if err := Available(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := Send(context.Background(), Message{Title: "hb · <b>", Body: "口令 <b>&", Link: "https://hb.lafi.sh/☕"}); err != nil {
		t.Fatal(err)
	}
	n := <-s.got
	if n.app != "hb" || n.title != "hb · <b>" || n.body != "口令 &lt;b&gt;&amp;" || len(n.actions) != 2 || n.actions[0] != "default" {
		t.Errorf("notified %+v", n)
	}
	for _, id := range []uint32{99, 7, 7} { // another program's, ours, ours again
		if err := conn.Emit(busPath, busName+".ActionInvoked", id, "default"); err != nil {
			t.Fatal(err)
		}
	}
	select {
	case link := <-opened:
		if link != "https://hb.lafi.sh/%E2%98%95" {
			t.Errorf("opened %q", link)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a click opened nothing")
	}
	select {
	case link := <-opened:
		t.Errorf("opened again: %q", link)
	case <-time.After(200 * time.Millisecond):
	}
}

func TestDesktopWithoutActionsShowsTheAddress(t *testing.T) {
	s, _ := desktopBus(t, "body")
	if err := Send(context.Background(), Message{Title: "hb", Body: "a<b", Link: "https://hb.lafi.sh/x"}); err != nil {
		t.Fatal(err)
	}
	if n := <-s.got; n.body != "a<b\nhttps://hb.lafi.sh/x" || len(n.actions) != 0 {
		t.Errorf("notified %+v", n)
	}
}

func TestNoDesktop(t *testing.T) {
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path=/nonexistent")
	if err := Available(context.Background()); !errors.Is(err, ErrUnavailable) {
		t.Errorf("err = %v", err)
	}
}
