package notify

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The script's way of taking its arguments, without showing anything.
func TestScriptTakesTheTextsAsArguments(t *testing.T) {
	m := Message{Title: `hb "; do shell script "x"`, Body: "-e 口令\n第二行"}
	args := scriptArgs(m)
	for i, a := range args {
		if strings.HasPrefix(a, "display") {
			args[i] = `return (item 1 of argv) & "|" & (item 2 of argv)`
		}
	}
	out, err := exec.Command(osascript, args...).CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if got := strings.TrimRight(string(out), "\n"); got != m.Title+"|"+m.Body {
		t.Errorf("got %q", got)
	}
}

func TestTerminalNotifierIsUsedWhenInstalled(t *testing.T) {
	dir := t.TempDir()
	said := filepath.Join(dir, "said")
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" > '" + said + "'\n"
	if err := os.WriteFile(filepath.Join(dir, "terminal-notifier"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	if err := Send(context.Background(), Message{Title: "hb · 包", Body: "[口令]", Link: "https://hb.lafi.sh/☕"}); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(said)
	if err != nil {
		t.Fatal(err)
	}
	if want := "-title\nhb · 包\n-message\n\\[口令]\n-open\nhttps://hb.lafi.sh/%E2%98%95\n"; string(got) != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
