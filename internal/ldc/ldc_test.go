package ldc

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

	"github.com/zalando/go-keyring"
)

const secret = "s3cret/+&key"

// credit is a Credit that keeps orders as the real one does: one per number.
type credit struct {
	orders map[string]string                // number → amount
	before func(w http.ResponseWriter) bool // answers instead of making the order
	after  func(w http.ResponseWriter) bool // answers instead, the order made
	status string
	posts  int
	bodies []string
}

func (f *credit) start(t *testing.T) (*Book, *Client) {
	t.Helper()
	keyring.MockInit()
	old := lookups
	lookups = []time.Duration{0}
	t.Cleanup(func() { lookups = old })
	if f.orders == nil {
		f.orders = map[string]string{}
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/lpay/distribute":
			f.posts++
			if id, key, _ := r.BasicAuth(); id != "app" || key != secret {
				answer(w, 401, "认证失败")
				return
			}
			raw, _ := io.ReadAll(r.Body)
			f.bodies = append(f.bodies, string(raw))
			var in struct {
				No     string `json:"out_trade_no"`
				Amount string `json:"amount"`
			}
			_ = json.Unmarshal(raw, &in)
			if f.before != nil && f.before(w) {
				return
			}
			if _, used := f.orders[in.No]; used {
				answer(w, 400, duplicateNo+" (SQLSTATE 23505)")
				return
			}
			f.orders[in.No] = in.Amount
			if f.after != nil && f.after(w) {
				return
			}
			fmt.Fprintf(w, `{"error_msg":"","data":{"trade_no":"77","out_trade_no":%q}}`, in.No)
		case "/epay/api.php":
			q := r.URL.Query()
			if q.Get("key") != secret {
				w.WriteHeader(400)
				io.WriteString(w, `{"code":-1,"msg":"商户信息不存在"}`)
				return
			}
			money, ok := f.orders[q.Get("out_trade_no")]
			if !ok {
				w.WriteHeader(404)
				io.WriteString(w, `{"code":-1,"msg":"订单不存在或已完成"}`)
				return
			}
			st := f.status
			if st == "" {
				st = "1"
			}
			fmt.Fprintf(w, `{"code":1,"msg":"ok","trade_no":"77","out_trade_no":%q,"pid":"app","money":%q,"status":%s}`, q.Get("out_trade_no"), money, st)
		}
	}))
	t.Cleanup(srv.Close)
	t.Setenv("HB_HOME", t.TempDir())
	t.Setenv(EnvOrigin, srv.URL)
	b, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	if err := b.SaveApp(App{Alias: "shop", ClientID: "app"}, secret); err != nil {
		t.Fatal(err)
	}
	c, err := b.Client(App{Alias: "shop", ClientID: "app"})
	if err != nil {
		t.Fatal(err)
	}
	return b, c
}

func answer(w http.ResponseWriter, status int, msg string) bool {
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"error_msg": msg, "data": nil})
	return true
}

func payment() Record {
	return Record{No: NewNo(), ClientID: "app", UserID: "9007199254740993", Username: "neo", Amount: 1050}
}

func TestPaySendsWhatCreditWants(t *testing.T) {
	f := &credit{}
	b, c := f.start(t)
	r, err := b.Send(context.Background(), c, payment(), false)
	if err != nil || r.State != StatePaid || r.TradeNo != "77" {
		t.Fatalf("%+v %v", r, err)
	}
	if !strings.Contains(f.bodies[0], `"user_id":9007199254740993,`) || !strings.Contains(f.bodies[0], `"amount":"10.50"`) {
		t.Fatal(f.bodies[0])
	}
	if got, _ := b.Record(r.No); got == nil || got.State != StatePaid {
		t.Fatalf("the record on disk: %+v", got)
	}
}

func TestALostAnswerIsLookedUpNotPaidAgain(t *testing.T) {
	for name, lost := range map[string]func(http.ResponseWriter) bool{
		"500":  func(w http.ResponseWriter) bool { return answer(w, 500, "boom") },
		"html": func(w http.ResponseWriter) bool { w.WriteHeader(502); io.WriteString(w, "<html>"); return true },
		"cut":  func(w http.ResponseWriter) bool { panic(http.ErrAbortHandler) },
		"429":  func(w http.ResponseWriter) bool { w.WriteHeader(429); return true },
	} {
		t.Run(name, func(t *testing.T) {
			f := &credit{after: lost}
			b, c := f.start(t)
			r, err := b.Send(context.Background(), c, payment(), false)
			if err != nil || r.State != StatePaid || f.posts != 1 || len(f.orders) != 1 {
				t.Fatalf("%+v %v, %d posts", r, err, f.posts)
			}
		})
	}
}

func TestAnUnclearAnswerStaysInDoubtUntilResent(t *testing.T) {
	f := &credit{before: func(w http.ResponseWriter) bool { return answer(w, 503, "busy") }}
	b, c := f.start(t)
	r, err := b.Send(context.Background(), c, payment(), false)
	if err != nil || r.State != StateUnknown || f.posts != 1 {
		t.Fatalf("%+v %v", r, err)
	}
	if old, _ := b.InDoubt("app", r.UserID, r.Amount); old == nil || old.No != r.No {
		t.Fatal("a payment in doubt must be found before the same one is made again")
	}
	if got, _ := b.Refresh(context.Background(), c, r); got.State != StateUnknown {
		t.Fatalf("no order yet proves nothing: %+v", got)
	}
	f.before = nil
	again, err := b.Send(context.Background(), c, r, true)
	if err != nil || again.State != StatePaid || again.No != r.No || len(f.orders) != 1 {
		t.Fatalf("%+v %v", again, err)
	}
	if old, _ := b.InDoubt("app", r.UserID, r.Amount); old != nil {
		t.Fatal("settled")
	}
}

func TestResendingAPaidOneFindsIt(t *testing.T) {
	f := &credit{}
	b, c := f.start(t)
	r := payment()
	f.orders[r.No] = "10.50"
	got, err := b.Send(context.Background(), c, r, true)
	if err != nil || got.State != StatePaid || len(f.orders) != 1 {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestARefusalOfASecondTrySaysNothingOfTheFirst(t *testing.T) {
	f := &credit{before: func(w http.ResponseWriter) bool { return answer(w, 400, "已超过每日限额") }}
	b, c := f.start(t)

	paid := payment()
	f.orders[paid.No] = "10.50"
	if got, _ := b.Send(context.Background(), c, paid, true); got.State != StatePaid {
		t.Fatalf("the first try had paid: %+v", got)
	}
	fresh := payment()
	fresh.CreatedAt = time.Now().Add(-10 * time.Second)
	if got, _ := b.Send(context.Background(), c, fresh, true); got.State != StateUnknown {
		t.Fatalf("the first try may still arrive: %+v", got)
	}
	old := payment()
	old.CreatedAt = time.Now().Add(-time.Hour)
	if got, _ := b.Send(context.Background(), c, old, true); got.State != StateRefused {
		t.Fatalf("long gone, and no order: %+v", got)
	}
}

func TestRefusals(t *testing.T) {
	for msg, status := range map[string]int{"余额不足": 400, "收款人不存在": 400, "认证失败": 401} {
		f := &credit{before: func(w http.ResponseWriter) bool { return answer(w, status, msg) }}
		b, c := f.start(t)
		if r, _ := b.Send(context.Background(), c, payment(), false); r.State != StateRefused {
			t.Errorf("%s: %+v", msg, r)
		}
		// the same words with another status prove nothing
		f.before = func(w http.ResponseWriter) bool { return answer(w, 500, msg) }
		if r, _ := b.Send(context.Background(), c, payment(), false); r.State != StateUnknown {
			t.Errorf("%s as a 500: %+v", msg, r)
		}
	}
}

func TestAnOrderOfAnotherAmountIsNotThisOne(t *testing.T) {
	f := &credit{}
	b, c := f.start(t)
	r := payment()
	f.orders[r.No] = "1.00"
	if got, _ := b.Send(context.Background(), c, r, true); got.State != StateUnknown || !strings.Contains(got.Message, "对不上") {
		t.Fatalf("%+v", got)
	}
}

func TestADisputedOrderIsNotPaid(t *testing.T) {
	f := &credit{status: "0"}
	b, c := f.start(t)
	r, _ := b.Send(context.Background(), c, payment(), false)
	if got, err := b.Refresh(context.Background(), c, r); err != nil || got.State != StateNotPaid {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestNothingIsSentWithoutARecord(t *testing.T) {
	f := &credit{}
	b, c := f.start(t)
	r := payment()
	r.No = "../evil"
	if _, err := b.Send(context.Background(), c, r, false); err == nil || f.posts != 0 {
		t.Fatalf("err=%v posts=%d", err, f.posts)
	}
}

func TestTheSecretIsNeverShown(t *testing.T) {
	c := &Client{Origin: "http://127.0.0.1:1", ClientID: "app", Secret: secret, HTTP: NewClient(Site{}, "", "").HTTP}
	c.HTTP.MaxRetries = 0
	for _, msg := range []string{c.Query(context.Background(), "x").Message, c.clean("bad key " + secret + "\x1b[31m")} {
		if strings.Contains(msg, secret) || strings.Contains(msg, "s3cret") || strings.Contains(msg, "\x1b") {
			t.Errorf("shown: %q", msg)
		}
	}
	if err := c.Check(context.Background()); err == nil || strings.Contains(err.Error(), "s3cret") {
		t.Errorf("%v", err)
	}
}

func TestAmounts(t *testing.T) {
	for in, want := range map[string]string{"10": "10.00", "0.5": "0.50", "10.05": "10.05", "0.01": "0.01"} {
		if a, err := ParseAmount(in); err != nil || a.String() != want {
			t.Errorf("%s: %s %v", in, a, err)
		}
	}
	for _, in := range []string{"", "0", "0.00", "-1", "+1", "1.001", "1e3", "01", ".5", "5.", "１", "1,000", " 1"} {
		if a, err := ParseAmount(in); err == nil {
			t.Errorf("%q passed as %s", in, a)
		}
	}
}

func TestBookKeepsSitesAndAppsApart(t *testing.T) {
	f := &credit{}
	b, _ := f.start(t)
	if err := b.SaveApp(App{Alias: "shop", ClientID: "other"}, "x"); err == nil {
		t.Error("an alias must not change its application")
	}
	if err := b.SaveApp(App{Alias: "shop2", ClientID: "app"}, "x"); err == nil {
		t.Error("one application, one alias")
	}
	if err := b.SaveContact(Contact{UserID: "1", Username: "Neo"}); err != nil {
		t.Fatal(err)
	}
	if c, _ := b.FindContact("neo"); c == nil || c.Username != "Neo" {
		t.Errorf("%+v", c)
	}
	_ = b.SaveContact(Contact{UserID: "1", Username: "neo2"}) // renamed
	if cs, _ := b.Contacts(); len(cs) != 1 || cs[0].Username != "neo2" {
		t.Errorf("%+v", cs)
	}
	t.Setenv(EnvOrigin, "")
	real, _ := Open()
	if cs, _ := real.Contacts(); len(cs) != 0 {
		t.Error("a test site's contacts reached the real one")
	}
	if apps, _ := real.Apps(); len(apps) != 0 {
		t.Error("a test site's applications reached the real one")
	}
}

func TestSentOn(t *testing.T) {
	f := &credit{}
	b, _ := f.start(t)
	now := time.Now()
	for i, r := range []Record{{State: StatePaid}, {State: StateUnknown}, {State: StateRefused}, {State: StatePaid, CreatedAt: now.AddDate(0, 0, -1)}} {
		r.No, r.Amount = fmt.Sprintf("n%d", i), 100
		if r.CreatedAt.IsZero() {
			r.CreatedAt = now
		}
		if err := b.SaveRecord(r); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := b.SentOn(now); err != nil || got != 200 {
		t.Fatalf("%v %v", got, err)
	}
}
