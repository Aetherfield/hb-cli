// Package ldc talks to LINUX DO Credit as one of its applications (集市 应用),
// with that application's Client ID and Client Secret: it pays someone, and
// looks an order up. What needs the person's own Credit login or their safe
// password (转账, the balance, the statement) is not here.
package ldc

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"hb/internal/provider/lafish"
	"hb/internal/store"
)

// ProductionOrigin is the real LINUX DO Credit.
const ProductionOrigin = "https://credit.linux.do"

// EnvOrigin points hb at a test copy of Credit, to develop against.
const EnvOrigin = "HB_CREDIT_ORIGIN"

// Site is the Credit deployment hb talks to.
type Site struct{ Origin string }

// CurrentSite reads the environment on every call; unset is production.
func CurrentSite() (Site, error) {
	raw := strings.TrimSpace(os.Getenv(EnvOrigin))
	if raw == "" {
		return Site{ProductionOrigin}, nil
	}
	origin, err := lafish.ParseOrigin(raw)
	if err != nil {
		return Site{}, fmt.Errorf("%s：%w", EnvOrigin, err)
	}
	return Site{origin}, nil
}

func (s Site) Production() bool { return s.Origin == ProductionOrigin }

// Key names the site's saved secrets: "" for production.
func (s Site) Key() string {
	if s.Production() {
		return ""
	}
	return s.Origin
}

// dir is where the site's applications, contacts and payments are kept. Each
// site has its own: a test contact must never be paid on the real one.
func (s Site) dir() (string, error) {
	home, err := store.Home()
	if err != nil {
		return "", err
	}
	u, err := url.Parse(s.Origin)
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "ldc", strings.NewReplacer(":", "_", "[", "", "]", "").Replace(u.Host)), nil
}
