package lafish

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"

	"hb/internal/auth"
)

// RecordOptions filters the account's own lists.
type RecordOptions struct {
	Status string // all | draft | active | ended | archived | finished (ended or archived)
	Cursor string
}

// HistorySummary is GET /api/me/history-summary. The sums are LDC only: 三方
// 积分, one's own share of one's own packet and payments that failed are not in
// them.
type HistorySummary struct {
	InitiatedCount    int    `json:"initiatedCount"`
	ParticipatedCount int    `json:"participatedCount"`
	SentAmount        string `json:"sentAmount"`
	ReceivedAmount    string `json:"receivedAmount"`
}

// SentPacket is one packet the account made, drafts included.
type SentPacket struct {
	ID                string                 `json:"id"`
	Title             string                 `json:"title"`
	Status            string                 `json:"status"`
	ParticipationMode string                 `json:"participationMode"`
	Funding           string                 `json:"funding,omitempty"`
	Points            *ActivityPoints        `json:"points,omitempty"`
	CreatedAt         string                 `json:"createdAt"`
	OpenedAt          string                 `json:"openedAt"`
	DeadlineAt        string                 `json:"deadlineAt"`
	ScheduledOpenAt   string                 `json:"scheduledOpenAt,omitempty"`
	TotalCount        int                    `json:"totalCount"` // the pool in 分, not a count, when PoolLeft is set
	ClaimedCount      int                    `json:"claimedCount"`
	PoolLeft          *string                `json:"poolLeft,omitempty"`
	Reward            *ActivityRewardSummary `json:"reward,omitempty"`
	Draw              *DrawSummary           `json:"draw,omitempty"`
	Stopped           bool                   `json:"stopped,omitempty"`
	FundsStopped      bool                   `json:"fundsStopped,omitempty"`
}

type SentList struct {
	Items      []SentPacket `json:"items"`
	NextCursor string       `json:"nextCursor"`
	Total      int          `json:"total"`
}

// Payment is how a share is being paid.
type Payment struct {
	Status      string `json:"status"` // pending | sending | reconciling | waiting | confirmed | attention | failed
	Reason      string `json:"reason,omitempty"`
	ConfirmedAt string `json:"confirmedAt,omitempty"`
	ResendUntil string `json:"resendUntil,omitempty"` // the claimant may send it again until then
}

// JoinedPacket is the packet a share or a registration was in.
type JoinedPacket struct {
	ID                string          `json:"id"`
	Title             string          `json:"title"`
	Status            string          `json:"status"`
	ParticipationMode string          `json:"participationMode"`
	Funding           string          `json:"funding,omitempty"`
	Points            *ActivityPoints `json:"points,omitempty"`
	Author            ActivityAuthor  `json:"author"`
}

// ClaimRecord is a share the account took. The 口令 it used is in the site's
// answer too; hb leaves it out.
type ClaimRecord struct {
	ID        string       `json:"id"`
	Activity  JoinedPacket `json:"activity"`
	ClaimedAt string       `json:"claimedAt"`
	Amount    string       `json:"amount"`
	Payment   *Payment     `json:"payment,omitempty"` // none when it went to 🐟额
	Self      bool         `json:"self,omitempty"`    // the sender's own share: never paid
}

// RegistrationRecord is a place in a timed draw.
type RegistrationRecord struct {
	ID           string       `json:"id"`
	Activity     JoinedPacket `json:"activity"`
	RegisteredAt string       `json:"registeredAt"`
	Status       string       `json:"status"` // registered | drawing | won | not_won
	DrawAt       string       `json:"drawAt,omitempty"`
	Claim        *struct {
		Amount  string   `json:"amount"`
		Payment *Payment `json:"payment,omitempty"`
		Self    bool     `json:"self,omitempty"`
	} `json:"claim,omitempty"`
}

// Participation is one line of what the account joined: a claim or a
// registration.
type Participation struct {
	Kind         string              `json:"kind"`
	Claim        *ClaimRecord        `json:"claim,omitempty"`
	Registration *RegistrationRecord `json:"registration,omitempty"`
}

type ParticipationList struct {
	Items      []Participation `json:"items"`
	NextCursor string          `json:"nextCursor"`
	Total      int             `json:"total"`
}

// UnitName is the unit of a packet's amounts (default "LDC").
func UnitName(p *ActivityPoints) string { return DiscoveryCard{Points: p}.Unit() }

func (l *Lafish) get(ctx context.Context, s auth.Session, path string, out any) error {
	raw, err := l.do(ctx, s, http.MethodGet, path, nil)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("lafish %s: bad JSON: %w", path, err)
	}
	return nil
}

func (o RecordOptions) query() string {
	q := url.Values{}
	if o.Status != "" {
		q.Set("status", o.Status)
	}
	if o.Cursor != "" {
		q.Set("cursor", o.Cursor)
	}
	if len(q) == 0 {
		return ""
	}
	return "?" + q.Encode()
}

// History reads the account's counts and sums.
func (l *Lafish) History(ctx context.Context, s auth.Session) (out HistorySummary, err error) {
	err = l.get(ctx, s, "/me/history-summary", &out)
	return out, err
}

// Sent reads one page of the packets the account made, newest first.
func (l *Lafish) Sent(ctx context.Context, s auth.Session, o RecordOptions) (out SentList, err error) {
	err = l.get(ctx, s, "/me/activities"+o.query(), &out)
	return out, err
}

// Joined reads one page of what the account took or registered for, newest first.
func (l *Lafish) Joined(ctx context.Context, s auth.Session, o RecordOptions) (out ParticipationList, err error) {
	err = l.get(ctx, s, "/me/participations"+o.query(), &out)
	return out, err
}
