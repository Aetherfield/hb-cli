package lafish

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"

	"hb/internal/auth"
)

// HumanCheckChallenge is supplied by the claim response, not by the packet's
// public humanCheck flag (the author can change that flag between requests).
type HumanCheckChallenge struct {
	Method   string `json:"method"`
	SiteKey  string `json:"siteKey"`
	Action   string `json:"action"`
	CData    string `json:"cData"`
	Endpoint string `json:"endpoint"`
}

// HumanCheckFunc returns a token from the selected local verification mode.
// A nil callback keeps the single-request behavior used by the MCP server.
type HumanCheckFunc func(context.Context, HumanCheckChallenge) (string, error)

var capSiteKey = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

func (c HumanCheckChallenge) validateCap(id string) error {
	if !capSiteKey.MatchString(c.SiteKey) || c.CData != id || (c.Action != "claim" && c.Action != "register") {
		return errors.New("lafish: Cap challenge does not match this packet/action")
	}
	site, err := CurrentSite()
	if err != nil {
		return err
	}
	if site.CapOrigin == "" {
		return fmt.Errorf("%s 要 Cap 验证，但不知道它的 Cap 在哪：用 %s 指定", site.Origin, EnvCapOrigin)
	}
	want := site.CapOrigin + "/" + c.SiteKey + "/scope/" + url.PathEscape(c.Action+":"+id) + "/"
	if c.Endpoint != want {
		return errors.New("lafish: unexpected Cap endpoint")
	}
	return nil
}

// ClaimCodeWithHumanCheck continues one submission after a Cap check. It
// preserves submissionId and input, and never retries a transport error or a
// second rejection. Browser interaction is injected by the CLI only.
func (l *Lafish) ClaimCodeWithHumanCheck(ctx context.Context, s auth.Session, id, input string, check HumanCheckFunc) (json.RawMessage, error) {
	return l.claimWithHumanCheck(ctx, s, id, map[string]any{
		"submissionId": newUUID(), "participationMode": "code", "input": input,
	}, check)
}

func (l *Lafish) ClaimDirectWithHumanCheck(ctx context.Context, s auth.Session, id string, check HumanCheckFunc) (json.RawMessage, error) {
	return l.claimWithHumanCheck(ctx, s, id, map[string]any{
		"submissionId": newUUID(), "participationMode": "direct",
	}, check)
}

// ClaimPasswordWithHumanCheck submits one 口令 on a packet's own page
// (participationMode "password"). submissionID and discoveryID continue a
// 首页口令 lookup (DiscoverRedemption: its ClaimSubmissionID and ID), as the
// site's own page does; both empty start a new attempt.
func (l *Lafish) ClaimPasswordWithHumanCheck(ctx context.Context, s auth.Session, id, password, submissionID, discoveryID string, check HumanCheckFunc) (json.RawMessage, error) {
	if submissionID == "" {
		submissionID = newUUID()
	}
	body := map[string]any{
		"submissionId": submissionID, "participationMode": "password", "password": password,
	}
	if discoveryID != "" {
		body["discoveryId"] = discoveryID
	}
	return l.claimWithHumanCheck(ctx, s, id, body, check)
}

// HumanCheckMethod reads which check a HUMAN_CHECK_REQUIRED answer asked for:
// "cap", "turnstile" (the field is absent for it), or "" when err is not one.
func HumanCheckMethod(err error) string {
	var ae *APIError
	if !errors.As(err, &ae) || ae.Code != "HUMAN_CHECK_REQUIRED" {
		return ""
	}
	var env struct {
		HumanCheck *HumanCheckChallenge `json:"humanCheck"`
	}
	if json.Unmarshal(ae.Body, &env) != nil || env.HumanCheck == nil {
		return "turnstile"
	}
	if env.HumanCheck.Method == "" {
		return "turnstile"
	}
	return env.HumanCheck.Method
}

func (l *Lafish) claimWithHumanCheck(ctx context.Context, s auth.Session, id string, body map[string]any, check HumanCheckFunc) (json.RawMessage, error) {
	path := "/activities/" + id + "/claim"
	raw, err := l.do(ctx, s, http.MethodPost, path, body)
	var ae *APIError
	if check == nil || !errors.As(err, &ae) || ae.Status != http.StatusForbidden || ae.Code != "HUMAN_CHECK_REQUIRED" {
		return raw, err
	}
	var env struct {
		HumanCheck HumanCheckChallenge `json:"humanCheck"`
	}
	if json.Unmarshal(ae.Body, &env) != nil || env.HumanCheck.Method != "cap" {
		return nil, err
	}
	if err := env.HumanCheck.validateCap(id); err != nil {
		return nil, err
	}
	token, err := check(ctx, env.HumanCheck)
	if err != nil {
		return nil, fmt.Errorf("Cap: %w", err)
	}
	if token == "" || len(token) > 256 {
		return nil, errors.New("Cap: invalid verification token")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	body["humanToken"] = token
	return l.do(ctx, s, http.MethodPost, path, body)
}
