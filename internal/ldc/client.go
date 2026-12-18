package ldc

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"unicode"

	"hb/internal/httpx"
)

// Client is one application's access to Credit.
type Client struct {
	Origin   string
	ClientID string
	Secret   string
	HTTP     *httpx.Client
}

// NewClient makes a client for the site.
func NewClient(site Site, clientID, secret string) *Client {
	return &Client{Origin: site.Origin, ClientID: clientID, Secret: secret, HTTP: httpx.New()}
}

// Kind is what an answer proves about an order.
type Kind string

const (
	KindPaid     Kind = "paid"     // the order exists and succeeded
	KindNotPaid  Kind = "not_paid" // the order exists, and is not a success now (disputed or refunded)
	KindRefused  Kind = "refused"  // Credit said no before making an order
	KindMissing  Kind = "missing"  // a query found no such order
	KindConflict Kind = "conflict" // an order with this number exists, and it is not this one
	KindExists   Kind = "exists"   // this number was used before: look it up
	KindUnknown  Kind = "unknown"  // no proof either way: the money may have moved
)

// Result is what Credit answered.
type Result struct {
	Kind    Kind
	TradeNo string
	Amount  Amount // from a query
	Message string // why, in words that can be shown
}

// Payment is what to send.
type Payment struct {
	No       string // the order number, hb's own: Credit takes each only once per application
	UserID   string
	Username string
	Amount   Amount
	Remark   string
}

// NewNo makes an order number.
func NewNo() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return "hbcli_" + hex.EncodeToString(b[:])
}

var (
	noRe = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)
	idRe = regexp.MustCompile(`^[1-9][0-9]{0,18}$`)
	ciRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,200}$`)
)

// ValidUserID says whether s looks like a LINUX DO numeric id.
func ValidUserID(s string) bool { return idRe.MatchString(s) }

// ValidClientID says whether s looks like an application's Client ID.
func ValidClientID(s string) bool { return ciRe.MatchString(s) }

// duplicateNo is the database error Credit passes on for a number used before.
const duplicateNo = `ERROR: duplicate key value violates unique constraint "idx_orders_client_merchant_order"`

// refusals are the answers Credit gives before it makes an order. Anything
// that is not here proves nothing: the order may exist.
var refusals = map[int]map[string]string{
	http.StatusBadRequest: {
		"余额不足":         "应用主人的余额不足",
		"已超过每日限额":      "超过了应用主人的每日限额",
		"商户信息不存在":      "应用主人的账号不可用",
		"收款人不存在":       "Credit 里没有这个人：用户名和数字 ID 要对得上（用户名区分大小写），而且对方要登录过 Credit",
		"不能转账给自己":      "不能付给应用主人自己",
		"支付配置不存在":      "应用主人的支付等级没有配置",
		"金额必须大于0":      "数量要大于 0",
		"金额小数位数不能超过2位": "数量最多两位小数",
	},
	http.StatusUnauthorized: {
		"缺少认证信息":   "Client ID 或 Secret 不对",
		"认证格式错误":   "Client ID 或 Secret 不对",
		"认证信息解码失败": "Client ID 或 Secret 不对",
		"认证信息格式错误": "Client ID 或 Secret 不对",
		"认证失败":     "Client ID 或 Secret 不对",
	},
}

// Pay sends one payment, once. Only KindPaid and KindRefused settle it.
func (c *Client) Pay(ctx context.Context, p Payment) Result {
	if !ValidUserID(p.UserID) || p.Username == "" || p.Amount <= 0 || !noRe.MatchString(p.No) {
		return Result{Kind: KindRefused, Message: "付款信息不完整"}
	}
	// user_id is a number in Credit's schema; RawMessage keeps every digit.
	body, err := json.Marshal(struct {
		UserID   json.RawMessage `json:"user_id"`
		Username string          `json:"username"`
		Amount   string          `json:"amount"`
		No       string          `json:"out_trade_no"`
		Remark   string          `json:"remark,omitempty"`
	}{json.RawMessage(p.UserID), p.Username, p.Amount.String(), p.No, p.Remark})
	if err != nil {
		return Result{Kind: KindRefused, Message: err.Error()}
	}
	req, err := http.NewRequest(http.MethodPost, c.Origin+"/lpay/distribute", bytes.NewReader(body))
	if err != nil {
		return Result{Kind: KindRefused, Message: err.Error()}
	}
	req.SetBasicAuth(c.ClientID, c.Secret)
	req.Header.Set("Content-Type", "application/json")
	status, raw, err := c.send(ctx, req)
	if err != nil {
		return Result{Kind: KindUnknown, Message: c.clean(err.Error())}
	}
	var ans struct {
		Error *string `json:"error_msg"`
		Data  *struct {
			TradeNo string `json:"trade_no"`
			No      string `json:"out_trade_no"`
		} `json:"data"`
	}
	if json.Unmarshal(raw, &ans) != nil || ans.Error == nil {
		return Result{Kind: KindUnknown, Message: fmt.Sprintf("Credit 的回答看不懂（HTTP %d）", status)}
	}
	msg := *ans.Error
	if ans.Data == nil {
		if why, ok := refusals[status][msg]; ok {
			return Result{Kind: KindRefused, Message: why}
		}
		if status == http.StatusBadRequest && strings.HasPrefix(msg, duplicateNo) {
			return Result{Kind: KindExists, Message: "这个单号已经用过"}
		}
		return Result{Kind: KindUnknown, Message: fmt.Sprintf("HTTP %d %s", status, c.clean(msg))}
	}
	if status != http.StatusOK || msg != "" || ans.Data.TradeNo == "" {
		return Result{Kind: KindUnknown, Message: fmt.Sprintf("HTTP %d %s", status, c.clean(msg))}
	}
	if ans.Data.No != p.No {
		return Result{Kind: KindConflict, Message: "Credit 回的单号不是这一笔的"}
	}
	return Result{Kind: KindPaid, TradeNo: Clean(ans.Data.TradeNo), Amount: p.Amount}
}

// Query looks an order up by its number.
func (c *Client) Query(ctx context.Context, no string) Result {
	// Credit takes the secret in the address, so errors are never shown with it.
	q := url.Values{"pid": {c.ClientID}, "key": {c.Secret}, "out_trade_no": {no}}
	req, err := http.NewRequest(http.MethodGet, c.Origin+"/epay/api.php?"+q.Encode(), nil)
	if err != nil {
		return Result{Kind: KindUnknown, Message: "查询地址不对"}
	}
	status, raw, err := c.send(ctx, req)
	if err != nil {
		return Result{Kind: KindUnknown, Message: c.clean(err.Error())}
	}
	var ans struct {
		Code    json.Number `json:"code"`
		Msg     string      `json:"msg"`
		TradeNo string      `json:"trade_no"`
		No      string      `json:"out_trade_no"`
		PID     string      `json:"pid"`
		Money   string      `json:"money"`
		Status  json.Number `json:"status"`
	}
	if json.Unmarshal(raw, &ans) != nil {
		return Result{Kind: KindUnknown, Message: fmt.Sprintf("Credit 的回答看不懂（HTTP %d）", status)}
	}
	switch {
	case status == http.StatusNotFound && ans.Code == "-1" && ans.Msg == "订单不存在或已完成":
		return Result{Kind: KindMissing, Message: "Credit 里没有这个单号"}
	case status == http.StatusBadRequest && ans.Code == "-1" && ans.Msg == "商户信息不存在":
		return Result{Kind: KindRefused, Message: "Client ID 或 Secret 不对"}
	case status != http.StatusOK || ans.Code != "1":
		return Result{Kind: KindUnknown, Message: fmt.Sprintf("HTTP %d %s", status, c.clean(ans.Msg))}
	}
	amount, err := parseAmount(ans.Money)
	if err != nil || ans.TradeNo == "" || (ans.Status != "0" && ans.Status != "1") {
		return Result{Kind: KindUnknown, Message: "Credit 的回答不完整"}
	}
	r := Result{Kind: KindPaid, TradeNo: Clean(ans.TradeNo), Amount: amount}
	switch {
	case ans.PID != c.ClientID || ans.No != no:
		r.Kind, r.Message = KindConflict, "Credit 回的不是这一笔"
	case ans.Status == "0":
		r.Kind, r.Message = KindNotPaid, "订单现在不是成功状态（可能在争议中，或已退款）"
	}
	return r
}

// Check asks whether the Client ID and Secret work, by looking up a number
// that was never used: Credit checks them first. It moves nothing.
func (c *Client) Check(ctx context.Context) error {
	r := c.Query(ctx, NewNo())
	if r.Kind == KindMissing {
		return nil
	}
	return errors.New(r.Message)
}

func (c *Client) send(ctx context.Context, req *http.Request) (int, []byte, error) {
	req.Header.Set("Accept", "application/json")
	resp, err := c.HTTP.Do(ctx, req)
	if err != nil {
		var ue *url.Error // its text has the whole address, and so the secret
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return 0, nil, fmt.Errorf("连不上 Credit：%w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return 0, nil, fmt.Errorf("Credit 的回答没收完：%w", err)
	}
	return resp.StatusCode, raw, nil
}

// clean makes text from Credit safe to show, without the secret.
func (c *Client) clean(s string) string {
	if c.Secret != "" {
		s = strings.ReplaceAll(s, c.Secret, "***")
		s = strings.ReplaceAll(s, url.QueryEscape(c.Secret), "***")
	}
	s = Clean(s)
	if r := []rune(s); len(r) > 200 {
		s = string(r[:200]) + "…"
	}
	return s
}

// Clean drops what a terminal would act on (escape codes, line breaks, text
// direction marks) from text someone else wrote.
func Clean(s string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return -1
	}, s))
}
