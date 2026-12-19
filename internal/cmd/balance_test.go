package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"hb/internal/auth"
	"hb/internal/httpx"
	"hb/internal/provider/lafish"
)

func TestWithdraw(t *testing.T) {
	t.Setenv("HB_HOME", t.TempDir())
	available, enabled, lost, refuse := 1234, true, 0, ""
	status := "sent"
	var asked []map[string]any
	made := map[string]bool{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		item := func(state string) string {
			return fmt.Sprintf(`{"id":"w1","status":%q,"debitMinor":1000,"recipientUsername":"me","createdAt":1797000000000,"failure":"recipient","wait":null}`, state)
		}
		switch {
		case r.URL.Path == "/api/session":
			io.WriteString(w, `{"user":{"id":"u","username":"me"},"csrfToken":"c"}`)
		case r.Method == http.MethodPost:
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			asked = append(asked, body)
			if refuse != "" {
				w.WriteHeader(http.StatusConflict)
				fmt.Fprintf(w, `{"error":{"code":%q,"message":"改了"}}`, refuse)
				return
			}
			made[body["requestId"].(string)] = true
			if lost > 0 {
				lost--
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			fmt.Fprintf(w, `{"withdrawal":%s}`, item("sending"))
		case r.URL.Path == "/api/me/balance/withdrawals/w1":
			fmt.Fprintf(w, `{"withdrawal":%s}`, item(status))
		default:
			fmt.Fprintf(w, `{"settings":{"version":3,"withdrawEnabled":%v,"withdrawMinMinor":100,"withdrawMaxMinor":100000},
				"account":{"availableMinor":%d,"withdrawingMinor":0,"unclaimedMinor":50},"items":[{"type":"withdrawal","withdrawal":%s}]}`, enabled, available, item("sent"))
		}
	}))
	t.Cleanup(srv.Close)
	t.Setenv(lafish.EnvOrigin, srv.URL)
	cookie := auth.Session{Cookies: []auth.Cookie{{Name: "hb_session", Value: "x"}}, CSRF: "c", Site: srv.URL}
	s := cookie
	oldSession, oldPoll, oldWatch := claimSession, withdrawPoll, withdrawWatch
	claimSession = func(context.Context) (lafishSession, error) {
		return lafishSession{lf: &lafish.Lafish{HTTP: httpx.New()}, s: s}, nil
	}
	withdrawPoll, withdrawWatch = time.Millisecond, 5*time.Second
	t.Cleanup(func() { claimSession, withdrawPoll, withdrawWatch = oldSession, oldPoll, oldWatch })

	refused := func(want string, args ...string) {
		t.Helper()
		asked = nil
		if _, err := runCmd(t, append([]string{"withdraw"}, args...)...); err == nil || !strings.Contains(err.Error(), want) || len(asked) != 0 {
			t.Errorf("%v: %v, asked %v", args, err, asked)
		}
	}
	refused("二选一")
	refused("二选一", "1", "--all")
	refused("要你确认", "10")
	refused("可用只有 12.34", "20", "--yes")
	refused("至少 1.00", "0.5", "--yes")
	refused("写得不对", "1.234", "--yes")
	s = auth.Session{Token: "hbp_x", Site: srv.URL}
	refused("cookie", "10", "--yes")
	s = cookie
	enabled = false
	refused("暂停", "10", "--yes")
	enabled = true

	out, err := runCmd(t, "withdraw", "10", "--yes")
	if err != nil || len(asked) != 1 || asked[0]["amount"] != "10.00" || asked[0]["by"] != "debit" || asked[0]["settingsVersion"] != 3.0 || !strings.Contains(out, "已发放") {
		t.Fatalf("%v %v\n%s", err, asked, out)
	}

	// a lost answer: the same request again, so one 转出
	asked, made, lost = nil, map[string]bool{}, 1
	if _, err := runCmd(t, "withdraw", "--all", "--yes"); err != nil || len(asked) != 2 || len(made) != 1 || asked[1]["amount"] != "12.34" {
		t.Errorf("lost once: %v, %v", err, asked)
	}
	asked, lost = nil, 9
	if _, err := runCmd(t, "withdraw", "10", "--yes"); err == nil || !strings.Contains(err.Error(), "别直接再转") || len(asked) != 2 {
		t.Errorf("lost for good: %v, %d", err, len(asked))
	}
	lost = 0

	asked, refuse = nil, "BALANCE_SETTINGS_CHANGED"
	if _, err := runCmd(t, "withdraw", "10", "--yes"); err == nil || len(asked) != 1 || strings.Contains(err.Error(), "别直接再转") {
		t.Errorf("a plain refusal: %v, %d", err, len(asked))
	}
	refuse = ""

	status = "failed"
	if _, err := runCmd(t, "withdraw", "10", "--yes"); err == nil || !strings.Contains(err.Error(), "已退回") {
		t.Errorf("failed: %v", err)
	}

	available = 60 // under the least: only all of it
	status = "sent"
	asked = nil
	if _, err := runCmd(t, "withdraw", "--all", "--yes"); err != nil || len(asked) != 1 || asked[0]["amount"] != "0.60" {
		t.Errorf("the remainder: %v, %v", err, asked)
	}

	s = auth.Session{Token: "hbp_x", Site: srv.URL} // reading is open to a token
	if out, err := runCmd(t, "balance"); err != nil || !strings.Contains(out, "0.60 🐟") || !strings.Contains(out, "已发放") {
		t.Errorf("balance: %v\n%s", err, out)
	}
}
