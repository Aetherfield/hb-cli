package drip

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/coder/websocket"

	"hb/internal/auth"
)

// What a person does with their own packets and 雨额. All but Checks and Live
// need the login cookie; a token may not.

// Checks are the 人机验证 a sender can choose now.
func (d *Drip) Checks(ctx context.Context) ([]string, error) {
	var r struct {
		On []string `json:"on"`
	}
	err := d.call(ctx, auth.Session{}, http.MethodGet, "/checks", nil, &r)
	return r.On, err
}

// Own is a packet the account sent, or took a share of.
type Own struct {
	Card
	Over   bool      `json:"over"`
	Amount *string   `json:"amount"` // the share taken; nil for one sent
	At     time.Time `json:"at"`
}

// Mine is a page of them, 30 at most, the newest first. Sum comes with the
// first page: of the sent ones it is what was taken.
type Mine struct {
	Sum *struct {
		N    int    `json:"n"`
		Drip string `json:"drip"`
		LDC  string `json:"ldc"`
	} `json:"sum,omitempty"`
	Items []Own `json:"items"`
	More  bool  `json:"more"`
}

// GetMine reads the page after the packet named by after, or the first.
func (d *Drip) GetMine(ctx context.Context, s auth.Session, got bool, after string) (Mine, error) {
	q := url.Values{}
	if got {
		q.Set("kind", "got")
	}
	if after != "" {
		q.Set("after", after)
	}
	path := "/mine"
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	var m Mine
	err := d.call(ctx, s, http.MethodGet, path, nil, &m)
	return m, err
}

// Close ends a packet of one's own; what nobody took goes back. Closing one
// that is over already changes nothing.
func (d *Drip) Close(ctx context.Context, s auth.Session, code string) error {
	var r struct {
		Balance string `json:"balance"`
	}
	return d.call(ctx, s, http.MethodPost, "/packets/"+code+"/close", struct{}{}, &r)
}

// AddPasswords gives a packet more 口令 and tells how many it has then. One it
// has already is not counted twice.
func (d *Drip) AddPasswords(ctx context.Context, s auth.Session, code string, passwords []string) (int, error) {
	var r struct {
		Count int `json:"count"`
	}
	err := d.call(ctx, s, http.MethodPost, "/packets/"+code+"/passwords", map[string]any{"passwords": passwords}, &r)
	return r.Count, err
}

// Payout is how the shares owed by a packet stand.
type Payout struct {
	Paused *string `json:"paused"`
	Unpaid int     `json:"unpaid"`
	Tried  int     `json:"tried"`
	Done   int     `json:"done"`
}

// PayOut has the site pay what a packet in LDC or points still owes, 12 at a
// time. Each share has its own order number, so none is paid twice.
func (d *Drip) PayOut(ctx context.Context, s auth.Session, code string) (Payout, error) {
	var r Payout
	err := d.call(ctx, s, http.MethodPost, "/packets/"+code+"/resume", struct{}{}, &r)
	return r, err
}

// System is another site's points. Account is who the saved key belongs to
// there; nil without a key.
type System struct {
	ID      string  `json:"id"`
	Name    string  `json:"name"`
	Unit    string  `json:"unit"`
	Step    int64   `json:"step"` // the smallest amount, in hundredths
	Host    string  `json:"host"`
	Account *string `json:"account"`
}

func (d *Drip) Systems(ctx context.Context, s auth.Session) ([]System, error) {
	var r struct {
		Items []System `json:"items"`
	}
	err := d.call(ctx, s, http.MethodGet, "/points", nil, &r)
	return r.Items, err
}

// Person is someone 雨额 can be sent to.
type Person struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
}

var cardRe = regexp.MustCompile(`^0254[0-9]{8}$`)

// CardNumber reads a card's number, with or without spaces and dashes.
func CardNumber(s string) (string, bool) {
	s = strings.NewReplacer(" ", "", "-", "").Replace(s)
	return s, cardRe.MatchString(s)
}

// FindPerson looks for a card's owner, or for exactly this username. Nobody:
// the site's missing.
func (d *Drip) FindPerson(ctx context.Context, s auth.Session, who string) (Person, error) {
	if n, ok := CardNumber(who); ok {
		var p Person
		err := d.call(ctx, s, http.MethodGet, "/card/"+n, nil, &p)
		return p, err
	}
	who = strings.TrimPrefix(strings.TrimSpace(who), "@")
	var r struct {
		Items []Person `json:"items"`
	}
	if err := d.call(ctx, s, http.MethodGet, "/users?q="+url.QueryEscape(who), nil, &r); err != nil {
		return Person{}, err
	}
	for _, p := range r.Items {
		if strings.EqualFold(p.Username, who) {
			return p, nil
		}
	}
	return Person{}, &APIError{Status: http.StatusNotFound, Code: "missing"}
}

// Transfer gives 雨额 to someone and tells the balance. However often the same
// number arrives, it is given once.
func (d *Drip) Transfer(ctx context.Context, s auth.Session, to int64, amount, remark, number string) (balance string, err error) {
	var r struct {
		Balance string `json:"balance"`
	}
	err = d.call(ctx, s, http.MethodPost, "/transfer", map[string]any{"to": to, "amount": amount, "remark": remark, "no": number}, &r)
	if err == nil && r.Balance == "" {
		err = &APIError{Status: http.StatusOK}
	}
	return r.Balance, err
}

// Event is what the page of a packet is told while it is open.
type Event struct {
	Left   *int   `json:"left,omitempty"`
	Taker  *Taker `json:"taker,omitempty"`
	Over   bool   `json:"over,omitempty"`
	Paused bool   `json:"paused,omitempty"`
}

// Live is an open line to a packet's room. The site only speaks on it.
type Live struct{ ws *websocket.Conn }

// OpenLive needs no login, and sends none.
func (d *Drip) OpenLive(ctx context.Context, code string) (*Live, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	ws, resp, err := websocket.Dial(ctx, d.BaseURL+"/api/packets/"+code+"/live", nil)
	if err != nil {
		if resp != nil && resp.StatusCode >= 400 {
			return nil, &APIError{Status: resp.StatusCode}
		}
		return nil, err
	}
	ws.SetReadLimit(1 << 20)
	return &Live{ws}, nil
}

// Next waits for the next event.
func (l *Live) Next(ctx context.Context) (Event, error) {
	var e Event
	_, b, err := l.ws.Read(ctx)
	if err != nil {
		return e, err
	}
	if json.Unmarshal(b, &e) != nil {
		return e, errors.New("drip: 看不懂站点推来的消息")
	}
	return e, nil
}

func (l *Live) Close() { _ = l.ws.CloseNow() }
