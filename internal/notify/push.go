package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"hb/internal/auth"
	"hb/internal/httpx"
	"hb/internal/store"
)

// The two services hb can push through.
const (
	Ntfy = "ntfy" // https://docs.ntfy.sh/publish/#publish-as-json
	Bark = "bark" // https://github.com/Finb/bark-server/blob/master/docs/API_V2.md
)

// Channel is where to push. Anyone with its address can push there too (and,
// with an ntfy topic, read it), so the address is a secret: it is kept in the
// keychain and shown nowhere.
type Channel struct {
	Kind string `json:"kind"`
	Host string `json:"host"` // all of the address that is shown

	base string // the server, without the last part
	key  string // ntfy's topic, Bark's device key
	auth string // an ntfy access token, if the server asks for one
}

var (
	topicRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	keyRe   = regexp.MustCompile(`^[A-Za-z0-9_-]{6,128}$`)
)

// NewChannel reads an address as the app shows it: https://ntfy.sh/<topic> or
// https://api.day.app/<device key>. Its errors do not repeat the address.
func NewChannel(kind, address, token string) (Channel, error) {
	u, err := url.Parse(strings.TrimSpace(address))
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return Channel{}, errors.New("地址写得不对，要完整的，以 https:// 开头")
	}
	if u.Scheme != "https" && (u.Scheme != "http" || !private(u.Hostname())) {
		return Channel{}, errors.New("地址要用 https（自己家里或本机的服务器可以用 http）")
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if kind == Bark && u.Hostname() == "api.day.app" {
		parts = parts[:1] // the app's example has a text after the key
	}
	c := Channel{Kind: kind, Host: u.Host, key: parts[len(parts)-1], auth: strings.TrimSpace(token)}
	u.Path = "/" + strings.Join(parts[:len(parts)-1], "/")
	c.base = strings.TrimRight(u.String(), "/")
	switch kind {
	case Ntfy:
		if !topicRe.MatchString(c.key) {
			return Channel{}, errors.New("ntfy 的地址要带主题名，像 https://ntfy.sh/你的主题")
		}
	case Bark:
		if !keyRe.MatchString(c.key) {
			return Channel{}, errors.New("Bark 的地址要带设备 key，像 https://api.day.app/你的key，后面的文字不用带")
		}
		if c.auth != "" {
			return Channel{}, errors.New("Bark 不用访问令牌")
		}
	default:
		return Channel{}, fmt.Errorf("只支持 %s 和 %s", Ntfy, Bark)
	}
	if strings.ContainsFunc(c.auth, func(r rune) bool { return r <= ' ' || r > '~' }) {
		return Channel{}, errors.New("访问令牌写得不对")
	}
	return c, nil
}

// private: a server at home or on this computer, where http is usual.
func private(host string) bool {
	if host == "localhost" || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".lan") {
		return true
	}
	ip, err := netip.ParseAddr(host)
	return err == nil && (ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast())
}

// Push sends m once; it is never tried again.
func (c Channel) Push(ctx context.Context, m Message) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	address, body := c.base, map[string]any{"title": m.Title}
	link := webLink(m.Link)
	if c.Kind == Ntfy {
		body["topic"], body["message"] = c.key, m.Body
		if link != "" {
			body["click"] = link
		}
	} else {
		address += "/push"
		body["device_key"], body["body"], body["group"] = c.key, m.Body, "hb"
		if link != "" {
			body["url"] = link
		}
	}
	if err := c.post(ctx, address, body); err != nil {
		return fmt.Errorf("%s（%s）：%w", c.Kind, c.Host, err)
	}
	return nil
}

func (c Channel) post(ctx context.Context, address string, body any) error {
	b, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequest(http.MethodPost, address, bytes.NewReader(b))
	if err != nil {
		return errors.New("地址写得不对")
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	if c.auth != "" {
		req.Header.Set("Authorization", "Bearer "+c.auth)
	}
	resp, err := httpx.New().Do(ctx, req)
	if err != nil {
		var ue *url.Error // it repeats the address, which can hold the key
		if errors.As(err, &ue) {
			return ue.Err
		}
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	switch {
	case resp.StatusCode/100 == 2:
		return nil
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return fmt.Errorf("HTTP %d，没有权限往这里推", resp.StatusCode)
	case resp.StatusCode/100 == 3:
		return fmt.Errorf("HTTP %d，服务器让去别的地址，hb 没有跟过去", resp.StatusCode)
	case c.Kind == Bark && resp.StatusCode/100 == 4:
		return fmt.Errorf("HTTP %d，设备 key 可能不对", resp.StatusCode)
	}
	return fmt.Errorf("HTTP %d", resp.StatusCode)
}

// Saved channels: one of each kind. notify.json lists them; their addresses
// are in the keychain, kept as a site's token is.

type secret struct {
	Address string `json:"address"`
	Auth    string `json:"auth,omitempty"`
}

func listPath() (string, error) {
	h, err := store.Home()
	if err != nil {
		return "", err
	}
	return filepath.Join(h, "notify.json"), nil
}

// Saved lists the channels, without their addresses.
func Saved() ([]Channel, error) {
	path, err := listPath()
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var list []Channel
	if err := json.Unmarshal(b, &list); err != nil {
		return nil, fmt.Errorf("%s 坏了：%w", path, err)
	}
	return list, nil
}

func saveList(list []Channel) error {
	path, err := listPath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func without(list []Channel, kind string) []Channel {
	return slices.DeleteFunc(slices.Clone(list), func(c Channel) bool { return c.Kind == kind })
}

func entry(kind string) string { return "notify:" + kind }

// Save keeps a channel, in place of an earlier one of its kind.
func Save(c Channel) error {
	list, err := Saved()
	if err != nil {
		return err
	}
	b, err := json.Marshal(secret{c.base + "/" + c.key, c.auth})
	if err != nil {
		return err
	}
	if err := auth.Save("notify", auth.Session{Provider: entry(c.Kind), Token: string(b)}); err != nil {
		return err
	}
	return saveList(append(without(list, c.Kind), c))
}

// Remove forgets a channel and its address.
func Remove(kind string) error {
	list, err := Saved()
	if err != nil {
		return err
	}
	rest := without(list, kind)
	if len(rest) == len(list) {
		return fmt.Errorf("没有存过 %s", kind)
	}
	if err := auth.DeleteSite("notify", entry(kind), ""); err != nil && !errors.Is(err, auth.ErrNoSession) {
		return err
	}
	return saveList(rest)
}

// Channels opens the saved channels, ready to push. One that cannot be opened
// is left out and told of in the error; the others still work.
func Channels() ([]Channel, error) {
	saved, err := Saved()
	if err != nil {
		return nil, err
	}
	var list []Channel
	var errs []error
	for _, c := range saved {
		if c, err := open(c.Kind); err != nil {
			errs = append(errs, err)
		} else {
			list = append(list, c)
		}
	}
	return list, errors.Join(errs...)
}

func open(kind string) (Channel, error) {
	s, err := auth.LoadSite("notify", entry(kind), "")
	if err != nil && !errors.Is(err, auth.ErrNoSession) {
		return Channel{}, fmt.Errorf("读不出 %s 的地址：%w", kind, err)
	}
	var kept secret
	if err != nil || json.Unmarshal([]byte(s.Token), &kept) != nil {
		return Channel{}, fmt.Errorf("%s 的地址不在了，重新运行 hb notify add %s", kind, kind)
	}
	return NewChannel(kind, kept.Address, kept.Auth)
}
