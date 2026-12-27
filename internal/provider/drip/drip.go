// Package drip is the provider for drip.abnt.it (Aetherfield/drip, AGPL-3.0),
// through the same JSON API its own pages use. The square, a packet, a topic's
// packets and a passcode lookup are public. The rest needs a 个人令牌 (its
// docs/api.md) or the login cookie (__Host-drip); the ledger and LDC packets
// need the cookie.
//
// Reads may be retried by httpx; a claim or a lookup is sent once, never again.
// Send carries a request ID, and may be repeated with the same one.
package drip

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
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
	// TokenPage is where a person makes or revokes a token.
	TokenPage = Base + "/connect?tab=tokens"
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
		Token: &provider.TokenLogin{
			Prefix:   "drip_pat_",
			CreateAt: "网页「接入 → 令牌」（" + TokenPage + "）",
			Valid:    tokenRe.MatchString,
		},
	}
}

// APIError is the site's refusal: its code, e.g. gone, already, password.
type APIError struct {
	Status int
	Code   string
}

var reasons = map[string]string{
	"login":         "登录已失效，运行 `hb login drip` 重新登录",
	"missing":       "找不到这个红包",
	"gone":          "手慢了，已经抢完了",
	"already":       "你已经抢过这个红包了",
	"not_open":      "还没到开抢时间",
	"expired":       "红包已经过期",
	"password":      "口令不对",
	"own":           "这个红包是你自己发的，自己抢不了",
	"paused":        "发红包的人那边付不出来了，红包先暂停",
	"no_credit":     "你的号还收不了 LDC：先去 https://credit.linux.do 登录一次；改过用户名的话，在 Drip 重新登录",
	"no_account":    "你在发积分的那个网站还没有账号，收不了：先去那边用 LINUX DO 登录一次",
	"bad_origin":    "站点没有接受这个请求的来源",
	"bad_input":     "站点说内容不对",
	"server":        "站点出错了",
	"down":          "站点暂时连不上数据库，过一会儿再试",
	"human":         "网页登录要先过人机验证，请到网页上领",
	"level":         "你的 LINUX DO 等级不够",
	"token":         "发红包的人不让令牌领，请到网页上领",
	"blocked":       "发红包的人把你拉黑了",
	"banned":        "这个号在 Drip 被封了",
	"check_off":     "选的人机验证，站点现在没有开",
	"balance":       "雨额不够",
	"held":          "雨额够，但是有一部分因为争议冻结着",
	"frozen":        "有争议没还清，还清前不能发",
	"limit":         "超过了令牌的每日上限（按北京时间算，退回的也占）",
	"conflict":      "这个单号发过别的内容，请到网页上看「我发的」",
	"link":          "自选链接已经有人用了，换一个",
	"not_yours":     "封面或自选链接要更高档的卡才能用，去掉或换一个",
	"no_points":     "站点没有这种三方积分，或者已经停用了",
	"no_key":        "没有这种积分的密钥，或者密钥失效了，先到网页上填好",
	"points_down":   "发积分的网站没有答复，没有发出去，过一会儿再试",
	"step":          "数量不是这种积分最小单位的整数倍，或者不够分",
	"entered":       "已经有人参加了，要等它自己结束",
	"cannot_add":    "加不了口令：只有自己发的、一开始就有口令、还没结束的红包能加，最多 32 个",
	"self":          "不能转给自己",
	"no_merchant":   "还没有在 Drip 配好 LDC 商户",
	"token_invalid": "令牌不对，或者已经删了，运行 `hb login drip` 重新登录",
	"token_scope":   "这个令牌不能做这件事。流水、LDC 和三方积分红包要用网页登录的 cookie；发红包要在建令牌的时候打开",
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
	Banned  *struct {
		Reason string `json:"reason"`
	} `json:"banned"`
	Token *struct { // set when a token asked
		Name      string  `json:"name"`
		Send      bool    `json:"send"`
		Limit     *string `json:"limit"` // a day, Beijing time
		SentToday string  `json:"sentToday"`
	} `json:"token,omitempty"`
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
	Currency string    `json:"currency"`       // drip | ldc | points
	Unit     string    `json:"unit,omitempty"` // of points, as their site calls them
	Kind     string    `json:"kind"`           // lucky | equal | code | riddle
	Title    string    `json:"title"`
	Total    string    `json:"total"`
	Count    int       `json:"count"`
	Left     int       `json:"left"`
	Pool     string    `json:"pool,omitempty"` // what is left of a riddle's
	OpenAt   time.Time `json:"openAt"`
	Sender   string    `json:"sender"`
	More     int       `json:"more,omitempty"` // on the square: how many others of the sender's can be had
}

type cards struct {
	Items []Card `json:"items"`
}

// Square lists the public packets that are running or about to open: one a
// sender, 30 at most. With by, a username, that sender's that can still be had
// (100 at most).
func (d *Drip) Square(ctx context.Context, by string) ([]Card, error) {
	path := "/square"
	if by != "" {
		path += "?by=" + url.QueryEscape(by)
	}
	var r cards
	err := d.call(ctx, auth.Session{}, http.MethodGet, path, nil, &r)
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

// King is a title a taker holds. Ms is how long after the opening they took it.
type King struct {
	Username string `json:"username"`
	Amount   string `json:"amount"`
	Ms       int64  `json:"ms"`
}

// Points are another site's, which the sender pays a packet with.
type Points struct {
	Name string `json:"name"`
	Unit string `json:"unit"`
	Host string `json:"host"`
}

// Packet is a packet's page. Mine and Pay are the viewer's, when signed in.
type Packet struct {
	Code        string    `json:"code"`
	Currency    string    `json:"currency"`
	Points      *Points   `json:"points,omitempty"` // set when Currency is points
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
	MinLevel    int       `json:"minLevel"`
	TooLow      bool      `json:"tooLow"`
	Blocked     bool      `json:"blocked"`
	TokensOk    *bool     `json:"tokensOk"`
	Checks      []string  `json:"checks"` // 人机验证 asked on the page; a token is not asked
	Mine        *string   `json:"mine"`
	Pay         *string   `json:"pay"` // an LDC share's payment: pending | done | failed
	Sender      struct {
		Username string `json:"username"`
	} `json:"sender"`
	Takers []Taker `json:"takers"` // the latest 30
	// The titles. The last three need three takers; slowest and twins also a finished packet.
	Luckiest   *King    `json:"luckiest,omitempty"`
	Fastest    *King    `json:"fastest,omitempty"`
	Unluckiest *King    `json:"unluckiest,omitempty"`
	Slowest    *King    `json:"slowest,omitempty"`
	Twins      []string `json:"twins,omitempty"`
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

// Send makes a packet of body. However often the same request ID arrives, the
// site makes one, and answers with that one again.
func (d *Drip) Send(ctx context.Context, s auth.Session, requestID string, body map[string]any) (code string, err error) {
	in := maps.Clone(body)
	in["requestId"] = requestID
	var r struct {
		Code string `json:"code"`
	}
	if err := d.call(ctx, s, http.MethodPost, "/packets", in, &r); err != nil {
		return "", err
	}
	if !codeRe.MatchString(r.Code) {
		return "", &APIError{Status: http.StatusOK}
	}
	return r.Code, nil
}

// Link is a packet's page.
func Link(code string) string { return Base + "/r/" + code }

var (
	tokenRe = regexp.MustCompile(`^drip_pat_[0-9a-f]{64}$`)
	codeRe  = regexp.MustCompile(`^[a-z0-9]{4,16}$`) // 8, or as the sender chose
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

// ParseRef reads a packet's link or its code.
func ParseRef(s string) (string, error) {
	if code, ok := ParseLink(s); ok {
		return code, nil
	}
	if s = strings.TrimSpace(s); codeRe.MatchString(s) {
		return s, nil
	}
	return "", fmt.Errorf("认不出这个红包：%q。可以粘贴红包链接（%s/r/…）或链接最后那段编号", s, Base)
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
