package cmd

import (
	"fmt"
	"net/url"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"hb/internal/auth"
	"hb/internal/ldc"
	"hb/internal/provider"
	"hb/internal/provider/lafish"
	"hb/internal/store"
	"hb/internal/ui"
)

// siteKey is which deployment of its site a provider now points at: "" for
// the real one.
func siteKey(p provider.Provider) (string, error) {
	if s, ok := p.(provider.Sited); ok {
		return s.SiteKey()
	}
	return "", nil
}

// loadSession and deleteSession act on the session of the deployment the
// provider now points at, never another's.
func loadSession(prof, name string) (auth.Session, error) {
	p, err := provider.Get(name)
	if err != nil {
		return auth.Session{}, err
	}
	site, err := siteKey(p)
	if err != nil {
		return auth.Session{}, err
	}
	return auth.LoadSite(prof, name, site)
}

func deleteSession(prof, name string) error {
	p, err := provider.Get(name)
	if err != nil {
		return err
	}
	site, err := siteKey(p)
	if err != nil {
		return err
	}
	return auth.DeleteSite(prof, name, site)
}

// announceSite runs before every command: a bad address stops it, and a site
// that is not the real one is said on stderr (stdout may be JSON or MCP).
func announceSite(cmd *cobra.Command) error {
	if strings.HasPrefix(cmd.Name(), "__complete") {
		return nil
	}
	site, err := lafish.CurrentSite()
	if err != nil {
		return err
	}
	if !site.Production() {
		w := cmd.ErrOrStderr()
		fmt.Fprintln(w, ui.For(w).Warn("[测试站] lafish → "+site.Origin+"（"+lafish.EnvOrigin+"）"))
	}
	if strings.HasPrefix(cmd.CommandPath()+" ", "hb ldc ") {
		credit, err := ldc.CurrentSite()
		if err != nil {
			return err
		}
		if !credit.Production() {
			w := cmd.ErrOrStderr()
			fmt.Fprintln(w, ui.For(w).Warn("[测试站] Credit → "+credit.Origin+"（"+ldc.EnvOrigin+"）"))
		}
	}
	return nil
}

// mcpHome is where hb mcp keeps its limits and audit log. A test site has its
// own, so trying things there neither uses up nor pauses the real one's.
func mcpHome() (string, error) {
	home, err := store.Home()
	if err != nil {
		return "", err
	}
	site, err := lafish.CurrentSite()
	if err != nil || site.Production() {
		return home, err
	}
	u, err := url.Parse(site.Origin)
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "sites", strings.NewReplacer(":", "_", "[", "", "]", "").Replace(u.Host)), nil
}
