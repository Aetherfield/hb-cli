// Package store holds on-disk state: the TOML config (and, later, the
// keychain wrapper and SQLite ledger).
package store

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/pelletier/go-toml/v2"
)

// Limits are the spend guardrails, in LDC. Zero means "not set": a payment is
// then only made when the person confirms it on a terminal, never by --yes.
type Limits struct {
	PerCommand float64 `toml:"per_command"`
	Daily      float64 `toml:"daily"`
}

// Watch is hb watch's own settings.
type Watch struct {
	Notify string `toml:"notify"` // off | manual | all; empty is off
}

// Update is whether hb looks, once a day, for a newer release.
type Update struct {
	Check bool `toml:"check"`
}

// Telemetry is whether playing 矿洞夺宝 is reported as played with hb.
type Telemetry struct {
	Enabled bool `toml:"enabled"`
}

// SendLimit caps what hb send, or hb drip send, opens in one currency; zero is no cap.
type SendLimit struct {
	Batch float64 `toml:"batch"` // in one command
	Daily float64 `toml:"daily"` // in a day, by one account
}

type Config struct {
	Lang           string `toml:"lang"`
	DefaultProfile string `toml:"default_profile"`
	Limits         Limits `toml:"limits"`
	Watch          Watch  `toml:"watch"`
	// Send is by currency: "fish", "ldc", or a 三方积分's name.
	Send      map[string]SendLimit `toml:"send,omitempty"`
	Update    Update               `toml:"update"`
	Telemetry Telemetry            `toml:"telemetry"`
}

// Home returns the hb data directory: $HB_HOME, else the user config dir + "hb".
func Home() (string, error) {
	if h := os.Getenv("HB_HOME"); h != "" {
		return h, nil
	}
	d, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, "hb"), nil
}

func configPath() (string, error) {
	h, err := Home()
	if err != nil {
		return "", err
	}
	return filepath.Join(h, "config.toml"), nil
}

// Default returns the config used when no file exists yet.
func Default() Config {
	return Config{DefaultProfile: "default", Update: Update{Check: true}, Telemetry: Telemetry{Enabled: true}}
}

// Load reads the config; a missing file yields Default().
func Load() (Config, error) {
	p, err := configPath()
	if err != nil {
		return Config{}, err
	}
	b, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return Default(), nil
	}
	if err != nil {
		return Config{}, err
	}
	c := Default()
	if err := toml.Unmarshal(b, &c); err != nil {
		return Config{}, err
	}
	return c, nil
}

// Save writes the config atomically with owner-only permissions.
func Save(c Config) error {
	p, err := configPath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	b, err := toml.Marshal(c)
	if err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}
