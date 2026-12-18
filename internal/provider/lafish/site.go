package lafish

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"strings"

	"hb/internal/auth"
)

// The production site, and its Cap service.
const (
	ProductionOrigin    = "https://hb.lafi.sh"
	productionCapOrigin = "https://cap.lafi.sh"
)

// EnvOrigin and EnvCapOrigin point hb at another deployment of the same site,
// to develop and test against. Cap has an origin of its own, so it cannot be
// worked out from the site's.
const (
	EnvOrigin    = "HB_LAFISH_ORIGIN"
	EnvCapOrigin = "HB_LAFISH_CAP_ORIGIN"
)

// Site is the lafish deployment hb talks to.
type Site struct {
	Origin    string // e.g. https://hb.lafi.sh, no trailing slash
	CapOrigin string // "" when a test site's Cap was not given
}

// CurrentSite reads the environment on every call. With neither variable set
// it is production.
func CurrentSite() (Site, error) {
	prod := Site{ProductionOrigin, productionCapOrigin}
	rawOrigin, rawCap := strings.TrimSpace(os.Getenv(EnvOrigin)), strings.TrimSpace(os.Getenv(EnvCapOrigin))
	if rawOrigin == "" {
		if rawCap != "" {
			return Site{}, fmt.Errorf("设了 %s 却没设 %s：线上站的 Cap 地址不能改", EnvCapOrigin, EnvOrigin)
		}
		return prod, nil
	}
	origin, err := parseOrigin(rawOrigin)
	if err != nil {
		return Site{}, fmt.Errorf("%s：%w", EnvOrigin, err)
	}
	capOrigin := ""
	if rawCap != "" {
		if capOrigin, err = parseOrigin(rawCap); err != nil {
			return Site{}, fmt.Errorf("%s：%w", EnvCapOrigin, err)
		}
	}
	if origin == ProductionOrigin {
		if capOrigin != "" && capOrigin != productionCapOrigin {
			return Site{}, fmt.Errorf("%s 是线上站，它的 Cap 地址不能改", EnvOrigin)
		}
		return prod, nil
	}
	return Site{origin, capOrigin}, nil
}

// parseOrigin accepts an https origin, or http on this computer only: a
// session must not cross a network in the clear.
func parseOrigin(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return "", errors.New("不是一个网址，要像 https://hb.example.com 或 http://127.0.0.1:4195")
	}
	if u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.Trim(u.Path, "/") != "" {
		return "", errors.New("只写到域名和端口为止，不带账号、路径和参数")
	}
	host := strings.ToLower(u.Host)
	switch u.Scheme {
	case "https":
		host = strings.TrimSuffix(host, ":443")
	case "http":
		if !loopback(u.Hostname()) {
			return "", errors.New("http 只能用于本机（127.0.0.1、localhost），别的地址要 https")
		}
		host = strings.TrimSuffix(host, ":80")
	default:
		return "", errors.New("只支持 https，或者本机的 http")
	}
	return u.Scheme + "://" + host, nil
}

func loopback(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func (s Site) Production() bool { return s.Origin == ProductionOrigin }

// Key names the site's saved sessions: "" for production (as in sessions saved
// before there was a choice), else the origin.
func (s Site) Key() string {
	if s.Production() {
		return ""
	}
	return s.Origin
}

// Origin is the current site's origin, for links and text. Requests go through
// CurrentSite, which can refuse.
func Origin() string {
	s, err := CurrentSite()
	if err != nil {
		return ProductionOrigin
	}
	return s.Origin
}

// SiteKey implements provider.Sited.
func (*Lafish) SiteKey() (string, error) {
	s, err := CurrentSite()
	if err != nil {
		return "", err
	}
	return s.Key(), nil
}

// sameSite refuses to send a session to a site it was not made on, whatever
// the caller loaded: a production token must never reach a test site.
func sameSite(s auth.Session) error {
	site, err := CurrentSite()
	if err != nil {
		return err
	}
	if s.Site != site.Key() {
		from := s.Site
		if from == "" {
			from = ProductionOrigin
		}
		return fmt.Errorf("这份登录是 %s 的，不会发给 %s；请先运行 `hb login lafish`", from, site.Origin)
	}
	return nil
}
