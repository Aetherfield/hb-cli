package lafish

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"

	"hb/internal/auth"
)

// Withdrawal is one 转出: 🐟 from the account's balance on the site to its own
// LINUX DO Credit account. Amounts are in hundredths, times in milliseconds.
type Withdrawal struct {
	ID                string `json:"id"`
	BusinessNo        string `json:"businessNo"`
	Status            string `json:"status"` // sending | sent | failed
	DebitMinor        int64  `json:"debitMinor"`
	RecipientUsername string `json:"recipientUsername"`
	CreatedAt         int64  `json:"createdAt"`
	Failure           string `json:"failure,omitempty"` // recipient | self_payment | configuration | validation
	Wait              string `json:"wait,omitempty"`    // queued | quota | funds | credentials | checking | attention
	ResumeAt          int64  `json:"resumeAt,omitempty"`
}

// Balance is the account's 🐟额, with its latest 转出.
type Balance struct {
	Settings struct {
		Version          int   `json:"version"`
		WithdrawEnabled  bool  `json:"withdrawEnabled"`
		WithdrawMinMinor int64 `json:"withdrawMinMinor"`
		WithdrawMaxMinor int64 `json:"withdrawMaxMinor"`
	} `json:"settings"`
	Account struct {
		AvailableMinor   int64 `json:"availableMinor"`
		WithdrawingMinor int64 `json:"withdrawingMinor"` // on its way out
		UnclaimedMinor   int64 `json:"unclaimedMinor"`   // in packets nobody has taken yet
	} `json:"account"`
	Items []struct {
		Withdrawal *Withdrawal `json:"withdrawal"`
	} `json:"items"`
}

// Balance reads 🐟额. An account that never had any gets BALANCE_NOT_OPEN.
func (l *Lafish) Balance(ctx context.Context, s auth.Session) (out Balance, err error) {
	err = l.get(ctx, s, "/me/balance?filter=withdrawal", &out)
	return out, err
}

// NewRequestID names one request; the site does a request once, however often
// it is sent.
func NewRequestID() string { return newUUID() }

// Withdraw asks for a 转出 of amount ("10.00") under the settings the person
// was shown. Sent again with the same requestID it returns the same 转出. Only
// the cookie session may: the site keeps it from personal tokens.
func (l *Lafish) Withdraw(ctx context.Context, s auth.Session, requestID string, settingsVersion int, amount string) (Withdrawal, error) {
	raw, err := l.do(ctx, s, http.MethodPost, "/me/balance/withdrawals", map[string]any{
		"requestId": requestID, "settingsVersion": settingsVersion, "by": "debit", "amount": amount,
	})
	if err != nil {
		return Withdrawal{}, err
	}
	return withdrawalOf(raw)
}

// Withdrawal reads one 转出.
func (l *Lafish) Withdrawal(ctx context.Context, s auth.Session, id string) (Withdrawal, error) {
	raw, err := l.do(ctx, s, http.MethodGet, "/me/balance/withdrawals/"+url.PathEscape(id), nil)
	if err != nil {
		return Withdrawal{}, err
	}
	return withdrawalOf(raw)
}

func withdrawalOf(raw json.RawMessage) (Withdrawal, error) {
	var out struct {
		Withdrawal Withdrawal `json:"withdrawal"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || out.Withdrawal.ID == "" {
		return Withdrawal{}, fmt.Errorf("lafish withdrawal: bad answer (%v)", err)
	}
	return out.Withdrawal, nil
}
