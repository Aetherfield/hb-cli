package lafish

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"hb/internal/httpx"
)

func capRequired(c HumanCheckChallenge) string {
	b, _ := json.Marshal(map[string]any{
		"error": map[string]string{"code": "HUMAN_CHECK_REQUIRED"}, "humanCheck": c,
	})
	return string(b)
}

func packetChallenge() HumanCheckChallenge {
	return HumanCheckChallenge{
		Method: "cap", SiteKey: "hb", Action: "claim", CData: "a1",
		Endpoint: "https://cap.lafi.sh/hb/scope/claim:a1/",
	}
}

func TestHumanCheckContinuesTheSameSubmission(t *testing.T) {
	for _, direct := range []bool{false, true} {
		t.Run(fmt.Sprint(direct), func(t *testing.T) {
			var sent []map[string]any
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "POST" || r.URL.Path != "/api/activities/a1/claim" || r.Header.Get("X-CSRF-Token") != "csrf-tok" {
					t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
				}
				var body map[string]any
				_ = json.NewDecoder(r.Body).Decode(&body)
				sent = append(sent, body)
				if len(sent) == 1 {
					w.WriteHeader(403)
					fmt.Fprint(w, capRequired(packetChallenge()))
				} else {
					fmt.Fprint(w, `{"result":"claimed"}`)
				}
			}))
			defer srv.Close()
			l := &Lafish{API: srv.URL + "/api", HTTP: httpx.New()}
			checks := 0
			check := func(_ context.Context, c HumanCheckChallenge) (string, error) {
				checks++
				if c != packetChallenge() {
					t.Fatalf("challenge=%+v", c)
				}
				return "id:verified", nil
			}
			var raw json.RawMessage
			var err error
			if direct {
				raw, err = l.ClaimDirectWithHumanCheck(context.Background(), sess(), "a1", check)
			} else {
				raw, err = l.ClaimCodeWithHumanCheck(context.Background(), sess(), "a1", "original input", check)
			}
			if err != nil || string(raw) != `{"result":"claimed"}` || checks != 1 || len(sent) != 2 {
				t.Fatalf("result=%s err=%v checks=%d requests=%d", raw, err, checks, len(sent))
			}
			if sent[0]["submissionId"] == "" || sent[0]["submissionId"] != sent[1]["submissionId"] || sent[1]["humanToken"] != "id:verified" {
				t.Fatalf("submission changed: %v", sent)
			}
			if _, ok := sent[0]["humanToken"]; ok {
				t.Fatal("initial request carried a human token")
			}
			delete(sent[1], "humanToken")
			before, _ := json.Marshal(sent[0])
			after, _ := json.Marshal(sent[1])
			if string(before) != string(after) {
				t.Fatalf("continuation changed body: %s / %s", before, after)
			}
		})
	}
}

func TestHumanCheckRefusesUnboundOrForeignEndpoints(t *testing.T) {
	for name, mutate := range map[string]func(*HumanCheckChallenge){
		"another packet":   func(c *HumanCheckChallenge) { c.CData = "a2" },
		"other action":     func(c *HumanCheckChallenge) { c.Action = "transfer" },
		"another scope":    func(c *HumanCheckChallenge) { c.Endpoint = "https://cap.lafi.sh/hb/scope/claim:a2/" },
		"local endpoint":   func(c *HumanCheckChallenge) { c.Endpoint = "http://127.0.0.1/admin/" },
		"lookalike host":   func(c *HumanCheckChallenge) { c.Endpoint = "https://cap.lafi.sh.evil.test/hb/scope/claim:a1/" },
		"userinfo":         func(c *HumanCheckChallenge) { c.Endpoint = "https://cap.lafi.sh@evil.test/hb/scope/claim:a1/" },
		"query":            func(c *HumanCheckChallenge) { c.Endpoint += "?target=evil" },
		"path in site key": func(c *HumanCheckChallenge) { c.SiteKey = "../hb" },
		"turnstile":        func(c *HumanCheckChallenge) { c.Method = "turnstile" },
	} {
		t.Run(name, func(t *testing.T) {
			c := packetChallenge()
			mutate(&c)
			calls := 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				w.WriteHeader(403)
				fmt.Fprint(w, capRequired(c))
			}))
			defer srv.Close()
			l := &Lafish{API: srv.URL, HTTP: httpx.New()}
			_, err := l.ClaimCodeWithHumanCheck(context.Background(), sess(), "a1", "x", func(context.Context, HumanCheckChallenge) (string, error) {
				t.Error("must not open a browser")
				return "id:token", nil
			})
			if err == nil || calls != 1 {
				t.Fatalf("err=%v requests=%d", err, calls)
			}
		})
	}
}

func TestHumanCheckStopsAfterCancelOrSecondRejection(t *testing.T) {
	for _, mode := range []string{"cancel", "empty", "nil", "rejected", "rate limited", "server error"} {
		t.Run(mode, func(t *testing.T) {
			calls, checks := 0, 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				status := 403
				if mode == "rate limited" {
					status = 429
				}
				if mode == "server error" {
					status = 503
				}
				w.WriteHeader(status)
				fmt.Fprint(w, capRequired(packetChallenge()))
			}))
			defer srv.Close()
			l := &Lafish{API: srv.URL, HTTP: httpx.New()}
			check := HumanCheckFunc(func(context.Context, HumanCheckChallenge) (string, error) {
				checks++
				if mode == "cancel" {
					return "", context.Canceled
				}
				if mode == "empty" {
					return "", nil
				}
				return "id:token", nil
			})
			if mode == "nil" {
				check = nil
			}
			_, err := l.ClaimCodeWithHumanCheck(context.Background(), sess(), "a1", "x", check)
			want := 1
			if mode == "rejected" {
				want = 2
			}
			if err == nil || calls != want || checks > 1 {
				t.Fatalf("err=%v requests=%d checks=%d", err, calls, checks)
			}
			if mode == "cancel" && !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
		})
	}
}

func TestPasswordClaimContinuesTheLookupThroughCap(t *testing.T) {
	var sent []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		sent = append(sent, body)
		if len(sent) == 1 {
			w.WriteHeader(403)
			fmt.Fprint(w, capRequired(packetChallenge()))
			return
		}
		fmt.Fprint(w, `{"result":"claimed"}`)
	}))
	defer srv.Close()
	l := &Lafish{API: srv.URL + "/api", HTTP: httpx.New()}
	check := func(context.Context, HumanCheckChallenge) (string, error) { return "id:verified", nil }
	if _, err := l.ClaimPasswordWithHumanCheck(context.Background(), sess(), "a1", "新年快乐abc", "sub-1", "disc-1", check); err != nil {
		t.Fatal(err)
	}
	if len(sent) != 2 {
		t.Fatalf("one submission, sent twice at most: %d", len(sent))
	}
	for i, b := range sent {
		if b["submissionId"] != "sub-1" || b["discoveryId"] != "disc-1" || b["password"] != "新年快乐abc" || b["participationMode"] != "password" {
			t.Fatalf("request %d does not continue the same submission: %v", i, b)
		}
	}
	if _, has := sent[0]["humanToken"]; has || sent[1]["humanToken"] != "id:verified" {
		t.Fatalf("humanToken only on the second: %v", sent)
	}
}

func TestHumanCheckMethodReadsTheAnswer(t *testing.T) {
	capErr := &APIError{Code: "HUMAN_CHECK_REQUIRED", Body: json.RawMessage(capRequired(packetChallenge()))}
	ts := &APIError{Code: "HUMAN_CHECK_REQUIRED", Body: json.RawMessage(`{"error":{"code":"HUMAN_CHECK_REQUIRED"},"humanCheck":{"siteKey":"k","action":"claim","cData":"a1"}}`)}
	other := &APIError{Code: "TOKEN_CLAIMS_OFF"}
	if HumanCheckMethod(capErr) != "cap" || HumanCheckMethod(ts) != "turnstile" || HumanCheckMethod(other) != "" || HumanCheckMethod(errors.New("x")) != "" {
		t.Fatal("wrong method")
	}
}
