package lafish

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"unicode/utf8"

	"hb/internal/auth"
)

// A 口令 as lafish accepts it (contracts passwordSchema): trimmed, 6–32
// characters, Han characters, ASCII letters and digits only.
var passwordRe = regexp.MustCompile(`^[\p{Han}A-Za-z0-9]+$`)

// NormalizePassword trims a 口令 and checks it the way lafish will. A 口令
// the site would refuse is never sent: a wrong one still costs the account
// an attempt and its cooldown.
func NormalizePassword(s string) (string, error) {
	p := strings.TrimSpace(s)
	if n := utf8.RuneCountInString(p); n < 6 || n > 32 || !passwordRe.MatchString(p) {
		return "", errors.New("口令须为 6–32 个字符，只能是汉字、英文字母和数字（lafish 的规则；不合格的不会发出去）")
	}
	return p, nil
}

// Redemption is a 首页口令 lookup (POST /redemptions/discover): which
// packets the 口令 matched. Nothing is claimed by it. Claiming one goes
// through ClaimPasswordWithHumanCheck with ClaimSubmissionID and ID.
type Redemption struct {
	ID                 string           `json:"id"`
	ClaimSubmissionID  string           `json:"claimSubmissionId"`
	Result             string           `json:"result"` // none | single | multiple
	SelectedActivityID string           `json:"selectedActivityId"`
	Items              []RedemptionItem `json:"items"`
	NextCursor         *string          `json:"nextCursor"`
	Total              *int             `json:"total"`
	AttemptCooldown    *AttemptCooldown `json:"attemptCooldown"`
}

// RedemptionItem is one matched packet (DiscoveryCard); only what hb shows.
type RedemptionItem struct {
	ID         string          `json:"id"`
	Title      string          `json:"title"`
	Status     string          `json:"status"`
	DeadlineAt string          `json:"deadlineAt"`
	HumanCheck bool            `json:"humanCheck"`
	MyClaim    json.RawMessage `json:"myClaim"`
}

// Claimed says whether this account already has its share of the packet.
func (i RedemptionItem) Claimed() bool {
	return len(i.MyClaim) > 0 && string(i.MyClaim) != "null"
}

// DiscoverRedemption looks a 口令 up across the site, once. It counts as one
// attempt for the account's 首页 cooldown, whatever it finds. Packets whose
// sender turned 首页兑换 off (强制专属页), or that refuse personal tokens when
// the session is one, are not matched here.
func (l *Lafish) DiscoverRedemption(ctx context.Context, s auth.Session, password string) (Redemption, error) {
	raw, err := l.do(ctx, s, http.MethodPost, "/redemptions/discover", map[string]any{
		"submissionId": newUUID(),
		"password":     password,
	})
	if err != nil {
		return Redemption{}, err
	}
	var r Redemption
	if err := json.Unmarshal(raw, &r); err != nil {
		return Redemption{}, errors.New("lafish: unexpected /redemptions/discover answer")
	}
	if r.ID == "" || r.ClaimSubmissionID == "" {
		return Redemption{}, errors.New("lafish: the lookup answer has no id to continue with")
	}
	return r, nil
}
