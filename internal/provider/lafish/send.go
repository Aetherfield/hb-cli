package lafish

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"

	"hb/internal/auth"
)

// ManagedPacket is one of the account's own packets, as only its sender reads
// it. Config is what it was made with, its 口令 included.
type ManagedPacket struct {
	ID              string         `json:"id"`
	Title           string         `json:"title"`
	Status          string         `json:"status"` // draft | active | ended | archived
	Version         int            `json:"version"`
	OpenedAt        string         `json:"openedAt"`
	ScheduledOpenAt string         `json:"scheduledOpenAt"`
	Config          map[string]any `json:"config"`
}

func managedOf(raw json.RawMessage, err error) (ManagedPacket, error) {
	if err != nil {
		return ManagedPacket{}, err
	}
	var out struct {
		Activity ManagedPacket `json:"activity"`
	}
	if json.Unmarshal(raw, &out) != nil || out.Activity.ID == "" || out.Activity.Version < 1 {
		return ManagedPacket{}, errors.New("lafish: unexpected answer about the packet")
	}
	return out.Activity, nil
}

// CreatePacket makes a draft. Sent again with the same requestID and the same
// packet, it returns the draft already made. Only the cookie session may.
func (l *Lafish) CreatePacket(ctx context.Context, s auth.Session, requestID string, packet map[string]any) (ManagedPacket, error) {
	return managedOf(l.do(ctx, s, http.MethodPost, "/activities", map[string]any{"requestId": requestID, "activity": packet}))
}

// OpenPacket opens a draft. One that is open already comes back as it is.
func (l *Lafish) OpenPacket(ctx context.Context, s auth.Session, id string, version int) (ManagedPacket, error) {
	return managedOf(l.do(ctx, s, http.MethodPost, "/me/activities/"+url.PathEscape(id)+"/open", map[string]any{"version": version}))
}

// OwnPacket reads one of the account's own packets.
func (l *Lafish) OwnPacket(ctx context.Context, s auth.Session, id string) (ManagedPacket, error) {
	return managedOf(l.do(ctx, s, http.MethodGet, "/me/activities/"+url.PathEscape(id), nil))
}

// SendTerms are the site's switches for what a packet may be sent with now,
// and the 🐟 the account has.
type SendTerms struct {
	Fish           bool  `json:"enabled"`
	AvailableMinor int64 `json:"availableMinor"`
	Raise          bool  `json:"raise"`
	Page           bool  `json:"page"`
	Convert        *struct {
		FeePercent float64 `json:"feePercent"`
	} `json:"convert"` // nil when it is off
}

// SendTerms reads them.
func (l *Lafish) SendTerms(ctx context.Context, s auth.Session) (out SendTerms, err error) {
	err = l.get(ctx, s, "/me/balance/hongbao", &out)
	return out, err
}

// PointsKey is a 三方积分 the account has pasted its key for.
type PointsKey struct {
	System struct {
		ID     string `json:"id"`
		Name   string `json:"name"`
		Unit   string `json:"unit"`
		Step   int64  `json:"step"` // in hundredths
		Status string `json:"status"`
	} `json:"system"`
	Key struct {
		Status string `json:"status"` // ok | invalid
	} `json:"key"`
}

// PointsKeys lists them.
func (l *Lafish) PointsKeys(ctx context.Context, s auth.Session) ([]PointsKey, error) {
	var out struct {
		Items []PointsKey `json:"items"`
	}
	err := l.get(ctx, s, "/me/points-keys", &out)
	return out.Items, err
}

// Issues are what INVALID_ACTIVITY says is wrong, field by field.
func (e *APIError) Issues() (out []string) {
	var env struct {
		Error struct {
			Issues []struct{ Path, Message string } `json:"issues"`
		} `json:"error"`
	}
	_ = json.Unmarshal(e.Body, &env)
	for _, i := range env.Error.Issues {
		if i.Path != "" {
			i.Message += "（" + i.Path + "）"
		}
		out = append(out, i.Message)
	}
	return out
}
