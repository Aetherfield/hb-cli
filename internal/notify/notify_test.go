package notify

import (
	"context"
	"os"
	"strings"
	"testing"
)

func TestOnlyWebLinksOpen(t *testing.T) {
	for link, want := range map[string]string{
		"https://hb.lafi.sh/🧧/☕":       "https://hb.lafi.sh/%F0%9F%A7%A7/%E2%98%95",
		"http://127.0.0.1:4195/x":      "http://127.0.0.1:4195/x",
		"file:///C:/Windows/calc.exe":  "",
		"ms-settings:":                 "",
		"calc.exe":                     "",
		"":                             "",
		"https://hb.lafi.sh/\x00":      "",
		"javascript://hb.lafi.sh/%0aa": "",
	} {
		if got := webLink(link); got != want {
			t.Errorf("webLink(%q) = %q, want %q", link, got, want)
		}
	}
}

// TestSendForReal shows one on this computer: HB_TEST_NOTIFY=1.
func TestSendForReal(t *testing.T) {
	if os.Getenv("HB_TEST_NOTIFY") == "" {
		t.Skip("HB_TEST_NOTIFY is not set")
	}
	m := Message{Title: "hb · 测试通知 🧧 <b>&\"'$env:PATH", Body: strings.Repeat("口令红包 ", 3) + "\n来自 @tester", Link: "https://hb.lafi.sh/"}
	if err := Send(context.Background(), m); err != nil {
		t.Fatal(err)
	}
}
