// Package drip is the provider for drip.abnt.it (Aetherfield/drip, AGPL-3.0),
// through the same JSON API its own pages use. The square, a packet, a topic's
// packets and a passcode lookup are public; the balance, the ledger and a
// claim need the login cookie (__Host-drip).
//
// Reads may be retried by httpx; a claim or a lookup is sent once, never again.
package drip

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"hb/internal/auth"
	"hb/internal/httpx"
	"hb/internal/provider"
)

const (
	Base       = "https://drip.abnt.it"
	cookieName = "__Host-drip"
)

func init() { provider.Register(&Drip{BaseURL: Base, HTTP: httpx.New()}) }

type Drip struct {
	BaseURL string // also the Origin sent on writes; only tests change it
	HTTP    *httpx.Client
}

func (*Drip) Name() string { return "drip" }

func (*Drip) LoginSpec() provider.LoginSpec {
	return provider.LoginSpec{
		URL:         Base + "/",
		ReadyJS:     `fetch('/api/me',{credentials:'include'}).then(r=>r.json()).then(j=>!!(j&&j.user)).catch(()=>false)`,
		CookieURLs:  []string{Base + "/"},
		CookieNames: []string{cookieName},
		NoExt:       true,
	}
}

// APIError is the site's refusal: its code, e.g. gone, already, password.
type APIError struct {
	Status int
	Code   string
}

var reasons = map[string]string{
	"login":      "登录已失效，运行 `hb login drip` 重新登录",
	"missing":    "找不到这个红包",
	"gone":       "手慢了，已经抢完了",
	"already":    "你已经抢过这个红包了",
	"not_open":   "还没到开抢时间",
	"expired":    "红包已经过期",
	"password":   "口令不对",
	"own":        "自己发的 LDC 红包自己抢不了",
	"paused":     "发红包的人那边付不出 LDC 了，红包先暂停",
	"no_credit":  "你的号还收不了 LDC：先去 https://credit.linux.do 登录一次；改过用户名的话，在 Drip 重新登录",
	"bad_origin": "站点没有接受这个请求的来源",
	"bad_input":  "站点说内容不对",
	"server":     "站点出错了",
}

func (e *APIError) Error() string {
	if r, ok := reasons[e.Code]; ok {
		return "drip: " + r
	}
	if e.Code != "" {
		return fmt.Sprintf("drip: %s（HTTP %d）", e.Code, e.Status)
	}
	return fmt.Sprintf("drip: HTTP %d，回复不是接口的 JSON", e.Status)
}

// ErrUnclear: a claim was sent and no usable answer came back, so it may or
// may not have gone through.
var ErrUnclear = errors.New("drip: 没收到明确的答复，这一次可能领到了，也可能没有")

func (d *Drip) call(ctx context.Context, s auth.Session, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, d.BaseURL+"/api"+path, body)
	if err != nil {
		return err
	}
	s.Apply(req)
	req.Header.Set("Accept", "application/json")
	if method != http.MethodGet {
		req.Header.Set("Origin", d.BaseURL)
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := d.HTTP.Do(ctx, req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		var e struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(b, &e)
		return &APIError{Status: resp.StatusCode, Code: e.Error}
	}
	if err := json.Unmarshal(b, out); err != nil {
		return &APIError{Status: resp.StatusCode}
	}
	return nil
}

// Me is the signed-in account. Amounts are decimal strings, as the site writes them.
type Me struct {
	User *struct {
		ID       int64   `json:"id"`
		Username string  `json:"username"`
		Name     *string `json:"name"`
	} `json:"user"`
	Balance string  `json:"balance"`
	Held    *string `json:"held"` // frozen because of someone's dispute
	Owed    *string `json:"owed"` // still to be paid back after a dispute
}

func (d *Drip) GetMe(ctx context.Context, s auth.Session) (Me, error) {
	var m Me
	if err := d.call(ctx, s, http.MethodGet, "/me", nil, &m); err != nil {
		return m, err
	}
	if m.User == nil { // an old cookie reads as nobody, not as an error
		return m, &APIError{Status: http.StatusUnauthorized, Code: "login"}
	}
	return m, nil
}

// Whoami implements provider.Provider.
func (d *Drip) Whoami(ctx context.Context, s auth.Session) (provider.Identity, error) {
	m, err := d.GetMe(ctx, s)
	if err != nil {
		return provider.Identity{}, err
	}
	return provider.Identity{ID: strconv.FormatInt(m.User.ID, 10), Username: m.User.Username}, nil
}

// Entry is one line of the ledger.
type Entry struct {
	ID    int64     `json:"id"`
	Delta string    `json:"delta"`
	After string    `json:"after"`
	Kind  string    `json:"kind"`
	At    time.Time `json:"at"`
	Title *string   `json:"title"`
	Code  *string   `json:"code"`
	Note  *string   `json:"note"`
}

// Ledger is the account's latest 50 changes of 雨额. LDC packets are not in it.
func (d *Drip) Ledger(ctx context.Context, s auth.Session) ([]Entry, error) {
	var r struct {
		Items []Entry `json:"items"`
	}
	err := d.call(ctx, s, http.MethodGet, "/wallet/ledger", nil, &r)
	return r.Items, err
}

// Card is a packet in a list.
type Card struct {
	Code     string    `json:"code"`
	Currency string    `json:"currency"` // drip | ldc
	Kind     string    `json:"kind"`     // lucky | equal
	Title    string    `json:"title"`
	Total    string    `json:"total"`
	Count    int       `json:"count"`
	Left     int       `json:"left"`
	OpenAt   time.Time `json:"openAt"`
	Sender   string    `json:"sender"`
}

type cards struct {
	Items []Card `json:"items"`
}

// Square lists the public packets that are running or about to open (30 at most).
func (d *Drip) Square(ctx context.Context) ([]Card, error) {
	var r cards
	err := d.call(ctx, auth.Session{}, http.MethodGet, "/square", nil, &r)
	return r.Items, err
}

// Topic lists the packets sent for a LINUX DO topic.
func (d *Drip) Topic(ctx context.Context, id int64) ([]Card, error) {
	var r cards
	err := d.call(ctx, auth.Session{}, http.MethodGet, "/topic/"+strconv.FormatInt(id, 10), nil, &r)
	return r.Items, err
}

// Find lists the running packets a passcode opens. It claims nothing.
func (d *Drip) Find(ctx context.Context, password string) ([]Card, error) {
	var r cards
	err := d.call(ctx, auth.Session{}, http.MethodPost, "/lookup", map[string]string{"password": password}, &r)
	return r.Items, err
}

// Taker is someone who took a share.
type Taker struct {
	Username string    `json:"username"`
	Amount   string    `json:"amount"`
	At       time.Time `json:"at"`
}

// Packet is a packet's page. Mine and Pay are the viewer's, when signed in.
type Packet struct {
	Code        string    `json:"code"`
	Currency    string    `json:"currency"`
	Kind        string    `json:"kind"`
	Title       string    `json:"title"`
	Total       string    `json:"total"`
	Count       int       `json:"count"`
	Left        int       `json:"left"`
	OpenAt      time.Time `json:"openAt"`
	ExpiresAt   time.Time `json:"expiresAt"`
	Over        bool      `json:"over"`
	Paused      bool      `json:"paused"`
	HasPassword bool      `json:"hasPassword"`
	Hint        *string   `json:"hint"`
	IsSender    bool      `json:"isSender"`
	Mine        *string   `json:"mine"`
	Pay         *string   `json:"pay"` // an LDC share's payment: pending | done | failed
	Sender      struct {
		Username string `json:"username"`
	} `json:"sender"`
	Takers []Taker `json:"takers"` // the latest 30
}

func (d *Drip) GetPacket(ctx context.Context, s auth.Session, code string) (Packet, error) {
	var p Packet
	err := d.call(ctx, s, http.MethodGet, "/packets/"+code, nil, &p)
	return p, err
}

// Claimed is a share taken. Balance is set for 雨额, Pay for LDC.
type Claimed struct {
	Amount  string `json:"amount"`
	Left    int    `json:"left"`
	Balance string `json:"balance,omitempty"`
	Pay     string `json:"pay,omitempty"`
}

// Claim takes one share. One request, never repeated: anything but the site's
// own refusal comes back as ErrUnclear.
func (d *Drip) Claim(ctx context.Context, s auth.Session, code, password string) (Claimed, error) {
	in := map[string]string{}
	if password != "" {
		in["password"] = password
	}
	var c Claimed
	err := d.call(ctx, s, http.MethodPost, "/packets/"+code+"/grab", in, &c)
	var ae *APIError
	var rl *httpx.RateLimitedError
	switch {
	case err == nil && c.Amount == "":
		return c, ErrUnclear
	case err == nil, errors.As(err, &rl):
		return c, err
	case errors.As(err, &ae) && ae.Code != "" && ae.Status < 500:
		return c, err
	}
	return c, fmt.Errorf("%w（%v）", ErrUnclear, err)
}

// Link is a packet's page.
func Link(code string) string { return Base + "/r/" + code }

var (
	codeRe  = regexp.MustCompile(`^[a-z0-9]{8}$`)
	topicRe = regexp.MustCompile(`^/t/(?:[^/]+/)?([1-9][0-9]{0,14})(?:/[0-9]+)?/?$`)
)

// ParseLink reads a packet's link; ok is false for anything else, a bare code included.
func ParseLink(s string) (code string, ok bool) {
	u, err := url.Parse(strings.TrimSpace(s))
	if err != nil || !strings.EqualFold(u.Host, "drip.abnt.it") || (u.Scheme != "https" && u.Scheme != "http") {
		return "", false
	}
	code, ok = strings.CutPrefix(strings.TrimSuffix(u.Path, "/"), "/r/")
	return code, ok && codeRe.MatchString(code)
}

// ParseRef reads a packet's link or its 8-character code.
func ParseRef(s string) (string, error) {
	if code, ok := ParseLink(s); ok {
		return code, nil
	}
	if s = strings.TrimSpace(s); codeRe.MatchString(s) {
		return s, nil
	}
	return "", fmt.Errorf("认不出这个红包：%q。可以粘贴红包链接（%s/r/…）或链接最后那 8 位编号", s, Base)
}

// ParseTopic reads a LINUX DO topic link or its number.
func ParseTopic(s string) (int64, error) {
	s = strings.TrimSpace(s)
	if u, err := url.Parse(s); err == nil && strings.EqualFold(u.Host, "linux.do") {
		if m := topicRe.FindStringSubmatch(u.EscapedPath()); m != nil {
			s = m[1]
		}
	}
	if id, err := strconv.ParseInt(s, 10, 64); err == nil && id > 0 && id < 1<<53 {
		return id, nil
	}
	return 0, fmt.Errorf("认不出这个帖子：%q。可以粘贴 https://linux.do/t/… 的链接或帖子编号", s)
}
