package lafish

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"hb/internal/auth"
	"hb/internal/ecoji"
)

// SquareOptions filters GET /api/discovery/activities.
type SquareOptions struct {
	Status string // all | upcoming | active | ended (default: active)
	Type   string // all | ldc | fixed | custom | random | timed_draw (default: all)
	Cursor string
}

// DiscoveryList is one page of the red-packet square.
type DiscoveryList struct {
	Total      int             `json:"total"`
	Items      []DiscoveryCard `json:"items"`
	NextCursor string          `json:"nextCursor"`
}

type ActivityAuthor struct {
	ID          string `json:"id"`
	Username    string `json:"username"`
	DisplayName string `json:"displayName"`
}

type ActivityPoints struct {
	Name string `json:"name"`
	Unit string `json:"unit"`
}

type PublicQuantity struct {
	Mode      string `json:"mode"` // exact | fuzzy | availability | pool | hidden
	Total     int    `json:"total"`
	Claimed   int    `json:"claimed"`
	Remaining int    `json:"remaining"`
	Available *bool  `json:"available"`
	Level     string `json:"level"` // plenty | limited | low | empty
	Left      string `json:"left"`  // code pool left, e.g. "12.50"
}

type ActivityRewardSummary struct {
	Mode               string `json:"mode"` // fixed | custom | random | timed_draw | code
	TotalAmount        string `json:"totalAmount"`
	UnitAmount         string `json:"unitAmount"`
	Count              *int   `json:"count"`
	ParticipantLimit   *int   `json:"participantLimit"`
	DistributeFullPool bool   `json:"distributeFullPool"`
	MinEach            string `json:"minEach"`
}

type DrawSummary struct {
	State            string `json:"state"` // waiting | settling | completed | empty
	DeadlineAt       string `json:"deadlineAt"`
	ClosedAt         string `json:"closedAt"`
	Reason           string `json:"reason"`
	RegisteredCount  *int   `json:"registeredCount"`
	WinnerCount      *int   `json:"winnerCount"`
	ParticipantLimit *int   `json:"participantLimit"`
}

type ScopeUser struct {
	Username    string `json:"username"`
	DisplayName string `json:"displayName"`
}

type PublicClaimScope struct {
	Levels []int       `json:"levels"`
	Users  []ScopeUser `json:"users"`
}

type MyClaimRef struct {
	ID           string `json:"id"`
	PaymentState string `json:"paymentState"`
}

type MyRegistrationRef struct {
	ID     string `json:"id"`
	Status string `json:"status"` // registered | drawing | won | not_won
}

type FundsPaused struct {
	StopAt string `json:"stopAt"`
}

// DiscoveryCard is one red packet listed on GET /api/discovery/activities.
type DiscoveryCard struct {
	ID                string                 `json:"id"`
	Title             string                 `json:"title"`
	Status            string                 `json:"status"`            // draft | active | ended | archived
	ParticipationMode string                 `json:"participationMode"` // direct | password | code
	Funding           string                 `json:"funding"`           // "" (merchant) | balance | points
	Points            *ActivityPoints        `json:"points"`
	Author            ActivityAuthor         `json:"author"`
	OpenedAt          string                 `json:"openedAt"`
	DeadlineAt        string                 `json:"deadlineAt"`
	ScheduledOpenAt   string                 `json:"scheduledOpenAt"`
	Quantity          PublicQuantity         `json:"quantity"`
	Reward            *ActivityRewardSummary `json:"reward"`
	Draw              *DrawSummary           `json:"draw"`
	HumanCheck        bool                   `json:"humanCheck"`
	HumanCheckMethod  string                 `json:"humanCheckMethod"`
	Scope             *PublicClaimScope      `json:"scope"`
	Stopped           bool                   `json:"stopped"`
	FundsStopped      bool                   `json:"fundsStopped"`
	FundsPaused       *FundsPaused           `json:"fundsPaused"`
	Page              json.RawMessage        `json:"page"`
	MyClaim           *MyClaimRef            `json:"myClaim"`
	MyRegistration    *MyRegistrationRef     `json:"myRegistration"`
}

// IsTimedDraw reports whether this packet is a timed-draw lottery (限时开奖),
// where participating registers for the draw rather than taking an instant share.
func (c DiscoveryCard) IsTimedDraw() bool {
	return c.Draw != nil || (c.Reward != nil && c.Reward.Mode == "timed_draw")
}

// Link returns the canonical browser URL for this packet.
func (c DiscoveryCard) Link() string {
	if code, err := ecoji.Encode(c.ID); err == nil {
		return Origin() + "/🧧/" + code
	}
	return Origin() + "/activities/" + c.ID
}

// Unit returns the currency/points unit of this packet (default "LDC").
func (c DiscoveryCard) Unit() string {
	if c.Points != nil && strings.TrimSpace(c.Points.Unit) != "" {
		return strings.TrimSpace(c.Points.Unit)
	}
	return "LDC"
}

// PageURL extracts the attached page's address from Page, if any.
func (c DiscoveryCard) PageURL() string {
	return (Activity{Page: c.Page}).PageURL()
}

// HasRemaining reports whether the packet still accepts claims or registrations.
func (c DiscoveryCard) HasRemaining() bool {
	if c.Stopped || c.FundsStopped {
		return false
	}
	if c.IsTimedDraw() {
		if c.Draw != nil {
			if c.Draw.State != "" && c.Draw.State != "waiting" {
				return false
			}
			if c.Draw.Reason == "full" {
				return false
			}
			if c.Draw.ParticipantLimit != nil && c.Draw.RegisteredCount != nil && *c.Draw.RegisteredCount >= *c.Draw.ParticipantLimit {
				return false
			}
		}
		return true
	}
	switch c.Quantity.Mode {
	case "exact":
		return c.Quantity.Remaining > 0
	case "fuzzy":
		return c.Quantity.Level != "empty"
	case "availability":
		return c.Quantity.Available == nil || *c.Quantity.Available
	case "pool":
		left := strings.TrimSpace(c.Quantity.Left)
		return left != "0" && left != "0.00"
	default:
		return true
	}
}

// ScopeAllows reports whether viewer satisfies the public claim scope. When the
// viewer's trust level is unknown (nil), a level-gated packet is treated as
// potentially allowed so the server makes the authoritative decision.
func (c DiscoveryCard) ScopeAllows(v Viewer) bool {
	if c.Scope == nil {
		return true
	}
	for _, u := range c.Scope.Users {
		if v.Username != "" && strings.EqualFold(u.Username, v.Username) {
			return true
		}
	}
	if len(c.Scope.Levels) > 0 {
		if v.TrustLevel == nil {
			return true
		}
		if slices.Contains(c.Scope.Levels, *v.TrustLevel) {
			return true
		}
	}
	return len(c.Scope.Levels) == 0 && len(c.Scope.Users) == 0
}

// ScopeSummary formats the claim scope into a short Chinese tag.
func (c DiscoveryCard) ScopeSummary() string {
	if c.Scope == nil {
		return ""
	}
	var parts []string
	if len(c.Scope.Levels) > 0 {
		lv := slices.Clone(c.Scope.Levels)
		slices.Sort(lv)
		strs := make([]string, len(lv))
		for i, n := range lv {
			strs[i] = fmt.Sprintf("Lv%d", n)
		}
		parts = append(parts, strings.Join(strs, "/"))
	}
	if n := len(c.Scope.Users); n > 0 {
		parts = append(parts, fmt.Sprintf("指定 %d 人", n))
	}
	if len(parts) == 0 {
		return ""
	}
	return "仅限 " + strings.Join(parts, " 或 ")
}

// ListSquare reads one page of GET /api/discovery/activities.
func (l *Lafish) ListSquare(ctx context.Context, s auth.Session, opts SquareOptions) (DiscoveryList, error) {
	q := url.Values{}
	status := opts.Status
	if status == "" {
		status = "active"
	}
	q.Set("status", status)
	typ := opts.Type
	if typ == "" {
		typ = "all"
	}
	q.Set("type", typ)
	if opts.Cursor != "" {
		q.Set("cursor", opts.Cursor)
	}
	raw, err := l.do(ctx, s, http.MethodGet, "/discovery/activities?"+q.Encode(), nil)
	if err != nil {
		return DiscoveryList{}, err
	}
	var out DiscoveryList
	if err := json.Unmarshal(raw, &out); err != nil {
		return DiscoveryList{}, fmt.Errorf("lafish /discovery/activities: bad JSON: %w", err)
	}
	return out, nil
}

type ClaimDetail struct {
	ID     string `json:"id"`
	Amount string `json:"amount"`
	Self   bool   `json:"self"`
}

type RegistrationDetail struct {
	ID           string `json:"id"`
	RegisteredAt string `json:"registeredAt"`
	Status       string `json:"status"`
	DrawAt       string `json:"drawAt"`
}

// ClaimOutcome is the parsed answer of POST /api/activities/:id/claim.
type ClaimOutcome struct {
	Result          string              `json:"result"`
	Claim           *ClaimDetail        `json:"claim"`
	Registration    *RegistrationDetail `json:"registration"`
	AttemptCooldown *AttemptCooldown    `json:"attemptCooldown"`
	Message         string              `json:"message"`
}

// ClaimDirectOutcome sends one direct claim (or timed-draw registration, which
// uses the same route and payload on lafish) and decodes the outcome.
func (l *Lafish) ClaimDirectOutcome(ctx context.Context, s auth.Session, id string) (ClaimOutcome, error) {
	raw, err := l.ClaimDirect(ctx, s, id)
	if err != nil {
		return ClaimOutcome{}, err
	}
	var out ClaimOutcome
	if err := json.Unmarshal(raw, &out); err != nil {
		return ClaimOutcome{}, fmt.Errorf("lafish /activities/%s/claim: bad JSON: %w", id, err)
	}
	return out, nil
}
