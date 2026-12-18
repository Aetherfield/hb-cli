package lafish

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"hb/internal/auth"
	"hb/internal/httpx"
)

func TestListSquareAndClaimDirectOutcome(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/session":
			w.Write([]byte(`{"user":{"id":"u1","username":"bob","displayName":"Bob","trustLevel":2,"linuxDoId":"100"},"csrfToken":null,"attemptCooldown":{"revision":1,"serverTime":1700000000000,"nextAllowedAt":1700000002000}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/discovery/activities":
			if got := r.URL.Query().Get("status"); got != "active" {
				t.Errorf("status=%q", got)
			}
			w.Write([]byte(`{"total":2,"nextCursor":null,"items":[
				{"id":"11111111-1111-4111-8111-111111111111","title":"福利红包","status":"active","participationMode":"direct",
				 "author":{"id":"u2","username":"alice"},"quantity":{"mode":"exact","total":10,"claimed":3,"remaining":7},
				 "reward":{"mode":"random","totalAmount":"10.00"},"myClaim":null},
				{"id":"22222222-2222-4222-8222-222222222222","title":"整点抽奖","status":"active","participationMode":"direct",
				 "author":{"id":"u2","username":"alice"},"quantity":{"mode":"exact","total":5,"claimed":0,"remaining":5},
				 "reward":{"mode":"timed_draw","totalAmount":"50.00"},"draw":{"state":"waiting","registeredCount":12},"myClaim":null,"myRegistration":null}
			]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/activities/11111111-1111-4111-8111-111111111111/claim":
			if got := r.Header.Get("Authorization"); got != "Bearer hbp_0123456789abcdef0123456789abcdef" {
				t.Errorf("auth=%q", got)
			}
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["participationMode"] != "direct" {
				t.Errorf("body=%v", body)
			}
			w.Write([]byte(`{"result":"claimed","claim":{"id":"c1","amount":"1.88"},"attemptCooldown":{"revision":2,"serverTime":1700000001000,"nextAllowedAt":1700000003000}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/activities/22222222-2222-4222-8222-222222222222/claim":
			w.Write([]byte(`{"result":"registered","registration":{"id":"r1","status":"registered","drawAt":"2026-11-28T12:00:00Z"}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	l := &Lafish{API: srv.URL + "/api", HTTP: httpx.New()}
	s := auth.Session{Provider: "lafish", Token: "hbp_0123456789abcdef0123456789abcdef"}

	v, err := l.GetViewer(context.Background(), s)
	if err != nil {
		t.Fatal(err)
	}
	if v.ID != "u1" || v.Username != "bob" || v.TrustLevel == nil || *v.TrustLevel != 2 || v.AttemptCooldown == nil || v.AttemptCooldown.NextAllowedAt != 1700000002000 {
		t.Fatalf("viewer=%+v", v)
	}

	sq, err := l.ListSquare(context.Background(), s, SquareOptions{Status: "active"})
	if err != nil {
		t.Fatal(err)
	}
	if len(sq.Items) != 2 || sq.Items[0].IsTimedDraw() || !sq.Items[1].IsTimedDraw() {
		t.Fatalf("items=%+v", sq.Items)
	}
	if !strings.HasPrefix(sq.Items[0].Link(), ProductionOrigin+"/🧧/") {
		t.Fatalf("link=%s", sq.Items[0].Link())
	}

	c1, err := l.ClaimDirectOutcome(context.Background(), s, sq.Items[0].ID)
	if err != nil || c1.Result != "claimed" || c1.Claim == nil || c1.Claim.Amount != "1.88" {
		t.Fatalf("c1=%+v err=%v", c1, err)
	}
	c2, err := l.ClaimDirectOutcome(context.Background(), s, sq.Items[1].ID)
	if err != nil || c2.Result != "registered" || c2.Registration == nil || c2.Registration.DrawAt != "2026-11-28T12:00:00Z" {
		t.Fatalf("c2=%+v err=%v", c2, err)
	}
}

func TestDiscoveryCardHelpers(t *testing.T) {
	lv1, lv3 := 1, 3
	card := DiscoveryCard{
		Scope: &PublicClaimScope{
			Levels: []int{2, 3},
			Users:  []ScopeUser{{Username: "SpecialUser"}},
		},
	}
	if card.ScopeAllows(Viewer{Username: "other", TrustLevel: &lv1}) {
		t.Error("Lv1 non-listed user should be out of scope")
	}
	if !card.ScopeAllows(Viewer{Username: "other", TrustLevel: &lv3}) {
		t.Error("Lv3 user should be in scope")
	}
	if !card.ScopeAllows(Viewer{Username: "specialuser", TrustLevel: &lv1}) {
		t.Error("named user should be in scope case-insensitively")
	}
	if !card.ScopeAllows(Viewer{Username: "other", TrustLevel: nil}) {
		t.Error("unknown trust level should defer to server")
	}
	if got := card.ScopeSummary(); got != "仅限 Lv2/Lv3 或 指定 1 人" {
		t.Errorf("ScopeSummary=%q", got)
	}

	reg, lim := 10, 10
	settled := DiscoveryCard{Draw: &DrawSummary{State: "settling"}}
	if settled.HasRemaining() {
		t.Error("settling draw cannot take new registrations")
	}
	full := DiscoveryCard{Draw: &DrawSummary{State: "waiting", RegisteredCount: &reg, ParticipantLimit: &lim}}
	if full.HasRemaining() {
		t.Error("full draw cannot take new registrations")
	}
}
