package ldc

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"hb/internal/auth"
)

// App is an application hb can pay from. The secret is in the OS keychain.
type App struct {
	Alias    string `json:"alias"`
	ClientID string `json:"client_id"`
	// Owner is whose balance it pays from, as the person said: Credit has no way
	// to ask. A transfer to this application is paid to them.
	Owner *Contact `json:"owner,omitempty"`
}

// Contact is someone whose numeric id is known.
type Contact struct {
	UserID    string    `json:"user_id"`
	Username  string    `json:"username"`
	Name      string    `json:"name,omitempty"`
	AvatarURL string    `json:"avatar_url,omitempty"`
	SavedAt   time.Time `json:"saved_at"`
}

// State is how far a payment got.
type State string

const (
	StateUnknown State = "unknown" // sent, or about to be: the money may have moved
	StatePaid    State = "paid"
	StateNotPaid State = "not_paid" // the order exists, and is not a success now
	StateRefused State = "refused"  // no order was made
)

// Record is one payment as this computer knows it.
type Record struct {
	No        string    `json:"out_trade_no"`
	ClientID  string    `json:"client_id"`
	UserID    string    `json:"user_id"`
	Username  string    `json:"username"`
	Amount    Amount    `json:"amount_minor"`
	Remark    string    `json:"remark,omitempty"`
	State     State     `json:"state"`
	TradeNo   string    `json:"trade_no,omitempty"`
	Message   string    `json:"message,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Book is what hb keeps for one Credit site: applications, contacts, payments.
type Book struct {
	Site Site
	dir  string
}

// Open gives the current site's book.
func Open() (*Book, error) {
	site, err := CurrentSite()
	if err != nil {
		return nil, err
	}
	dir, err := site.dir()
	if err != nil {
		return nil, err
	}
	return &Book{site, dir}, nil
}

func readJSON(path string, v any) error {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, v); err != nil {
		return fmt.Errorf("%s 坏了：%w", path, err)
	}
	return nil
}

// writeJSON replaces a file whole, and has it on the disk before it returns.
func writeJSON(path string, v any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".tmp-*") // owner-only
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(append(b, '\n'))
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

// Applications

var aliasRe = regexp.MustCompile(`^[\p{L}\p{N}][\p{L}\p{N}_-]{0,31}$`)

// ValidAlias says whether s can name an application.
func ValidAlias(s string) bool { return aliasRe.MatchString(s) }

func (b *Book) appsPath() string { return filepath.Join(b.dir, "apps.json") }

// Apps lists the applications, by alias.
func (b *Book) Apps() ([]App, error) {
	var apps []App
	err := readJSON(b.appsPath(), &apps)
	return apps, err
}

// The keychain entry of a secret: auth keeps it as it keeps a site's token.
func secretKey(clientID string) string { return "ldc:" + clientID }

// Conflict says why a cannot be saved beside the applications there are. An
// alias names one Client ID until removed.
func (b *Book) Conflict(a App) error {
	apps, err := b.Apps()
	if err != nil {
		return err
	}
	for _, old := range apps {
		if old.Alias == a.Alias && old.ClientID != a.ClientID {
			return fmt.Errorf("「%s」已经是另一个应用了；先 hb ldc remove %s，或者换个别名", a.Alias, a.Alias)
		}
		if old.Alias != a.Alias && old.ClientID == a.ClientID {
			return fmt.Errorf("这个 Client ID 已经存成「%s」了", old.Alias)
		}
	}
	return nil
}

// SaveApp keeps an application, or gives one already kept a new secret.
func (b *Book) SaveApp(a App, secret string) error {
	if err := b.Conflict(a); err != nil {
		return err
	}
	apps, err := b.Apps()
	if err != nil {
		return err
	}
	kept := apps[:0]
	for _, old := range apps {
		if old.Alias == a.Alias && a.Owner == nil {
			a.Owner = old.Owner // a new secret, the same application
		}
		if old.Alias != a.Alias {
			kept = append(kept, old)
		}
	}
	if err := auth.Save("ldc", auth.Session{Provider: secretKey(a.ClientID), Site: b.Site.Key(), Token: secret}); err != nil {
		return err
	}
	kept = append(kept, a)
	sort.Slice(kept, func(i, j int) bool { return kept[i].Alias < kept[j].Alias })
	return writeJSON(b.appsPath(), kept)
}

// SetOwner notes whose an application is.
func (b *Book) SetOwner(alias string, owner Contact) error {
	apps, err := b.Apps()
	if err != nil {
		return err
	}
	for i := range apps {
		if apps[i].Alias == alias {
			apps[i].Owner = &owner
			return writeJSON(b.appsPath(), apps)
		}
	}
	return fmt.Errorf("没有叫「%s」的应用", alias)
}

// RemoveApp forgets an application and its secret. Its payments stay.
func (b *Book) RemoveApp(alias string) error {
	apps, err := b.Apps()
	if err != nil {
		return err
	}
	for i, a := range apps {
		if a.Alias == alias {
			if err := auth.DeleteSite("ldc", secretKey(a.ClientID), b.Site.Key()); err != nil {
				return err
			}
			return writeJSON(b.appsPath(), append(apps[:i:i], apps[i+1:]...))
		}
	}
	return fmt.Errorf("没有叫「%s」的应用", alias)
}

// Client opens an application with its secret.
func (b *Book) Client(a App) (*Client, error) {
	s, err := auth.LoadSite("ldc", secretKey(a.ClientID), b.Site.Key())
	if errors.Is(err, auth.ErrNoSession) {
		return nil, fmt.Errorf("「%s」的 Secret 不在了，重新运行 hb ldc add %s", a.Alias, a.Alias)
	}
	if err != nil {
		return nil, err
	}
	return NewClient(b.Site, a.ClientID, s.Token), nil
}

// Contacts

func (b *Book) contactsPath() string { return filepath.Join(b.dir, "contacts.json") }

// Contacts lists everyone, by username.
func (b *Book) Contacts() ([]Contact, error) {
	var cs []Contact
	err := readJSON(b.contactsPath(), &cs)
	return cs, err
}

// FindContact looks someone up by username, whatever its case.
func (b *Book) FindContact(username string) (*Contact, error) {
	cs, err := b.Contacts()
	if err != nil {
		return nil, err
	}
	for _, c := range cs {
		if strings.EqualFold(c.Username, username) {
			return &c, nil
		}
	}
	return nil, nil
}

// SaveContact keeps someone, in place of whoever had the name or the id.
func (b *Book) SaveContact(c Contact) error {
	cs, err := b.Contacts()
	if err != nil {
		return err
	}
	kept := []Contact{c}
	for _, old := range cs {
		if !strings.EqualFold(old.Username, c.Username) && old.UserID != c.UserID {
			kept = append(kept, old)
		}
	}
	sort.Slice(kept, func(i, j int) bool {
		return strings.ToLower(kept[i].Username) < strings.ToLower(kept[j].Username)
	})
	return writeJSON(b.contactsPath(), kept)
}

// RemoveContact forgets someone.
func (b *Book) RemoveContact(username string) error {
	cs, err := b.Contacts()
	if err != nil {
		return err
	}
	for i, c := range cs {
		if strings.EqualFold(c.Username, username) {
			return writeJSON(b.contactsPath(), append(cs[:i:i], cs[i+1:]...))
		}
	}
	return fmt.Errorf("通讯录里没有 @%s", username)
}

// Payments: one file each, so that two hb at once never lose one another's.

func (b *Book) recordPath(no string) string { return filepath.Join(b.dir, "payments", no+".json") }

// SaveRecord writes a payment down. It must be called, and succeed, before
// the payment is sent: the number is the only way to ask what became of it.
func (b *Book) SaveRecord(r Record) error {
	if !noRe.MatchString(r.No) {
		return fmt.Errorf("单号 %q 不对", r.No)
	}
	return writeJSON(b.recordPath(r.No), r)
}

// Record reads one payment; nil when this computer did not make it.
func (b *Book) Record(no string) (*Record, error) {
	if !noRe.MatchString(no) {
		return nil, fmt.Errorf("单号 %q 不对", no)
	}
	var r Record
	if err := readJSON(b.recordPath(no), &r); err != nil || r.No == "" {
		return nil, err
	}
	return &r, nil
}

// Records lists the payments, newest first.
func (b *Book) Records() ([]Record, error) {
	dir := filepath.Join(b.dir, "payments")
	files, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Record
	for _, f := range files {
		if filepath.Ext(f.Name()) != ".json" {
			continue
		}
		var r Record
		if err := readJSON(filepath.Join(dir, f.Name()), &r); err != nil {
			return nil, err // a payment that cannot be read may be one still in doubt
		}
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	return out, nil
}
