package lafish

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"

	"hb/internal/auth"
)

// Person is someone who has signed in to the site.
type Person struct {
	LinuxDoID   string `json:"linuxDoId"`
	Username    string `json:"username"`
	DisplayName string `json:"displayName"`
	AvatarURL   string `json:"avatarUrl"`
}

// FindPerson looks someone up by LINUX DO username; nil when they have never
// been on the site.
func (l *Lafish) FindPerson(ctx context.Context, s auth.Session, username string) (*Person, error) {
	raw, err := l.do(ctx, s, http.MethodGet, "/people?username="+url.QueryEscape(username), nil)
	if err != nil {
		return nil, err
	}
	var out struct {
		Person *Person `json:"person"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("lafish /people: bad JSON: %w", err)
	}
	return out.Person, nil
}

// Merchant is an LDC application the account sends 红包 from.
type Merchant struct {
	ID                     string `json:"id"`
	Label                  string `json:"label"`
	ClientID               string `json:"clientId"`
	CredentialVerification struct {
		Status string `json:"status"` // unverified, checking, passed, rejected, unavailable
	} `json:"credentialVerification"`
	PublicationEligibility struct {
		Allowed bool   `json:"allowed"` // it can open 红包 now
		Reason  string `json:"reason"`
	} `json:"publicationEligibility"`
}

// CurrentMerchant is the application the account uses now; nil when none.
func (l *Lafish) CurrentMerchant(ctx context.Context, s auth.Session) (*Merchant, error) {
	raw, err := l.do(ctx, s, http.MethodGet, "/me/merchants", nil)
	if err != nil {
		return nil, err
	}
	var out struct {
		Current string     `json:"currentMerchantId"`
		Items   []Merchant `json:"items"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("lafish /me/merchants: bad JSON: %w", err)
	}
	if out.Current == "" {
		return nil, nil
	}
	for _, m := range out.Items {
		if m.ID == out.Current {
			return &m, nil
		}
	}
	return &Merchant{ID: out.Current}, nil
}

// AddMerchant gives the site an application's Client ID and Secret.
func (l *Lafish) AddMerchant(ctx context.Context, s auth.Session, label, clientID, secret string) (Merchant, error) {
	raw, err := l.do(ctx, s, http.MethodPost, "/me/merchants", map[string]any{
		"requestId": newUUID(), "mode": "real", "label": label, "clientId": clientID, "secret": secret,
	})
	if err != nil {
		return Merchant{}, err
	}
	var out struct {
		Merchant Merchant `json:"merchant"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return Merchant{}, fmt.Errorf("lafish /me/merchants: bad JSON: %w", err)
	}
	return out.Merchant, nil
}
