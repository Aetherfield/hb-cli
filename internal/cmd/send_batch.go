package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"hb/internal/ldc"
	"hb/internal/provider/drip"
	"hb/internal/provider/lafish"
	"hb/internal/store"
)

// How far one packet got. "making" and "opening" are written before the
// request goes out: found later, the site may or may not have done it.
const (
	sendPlanned = "planned"
	sendMaking  = "making"
	sendDraft   = "draft"
	sendOpening = "opening"
	sendOpen    = "open"
	sendFailed  = "failed" // the site would not make it
)

type sendRow struct {
	Line      int        `json:"line"`
	Title     string     `json:"title"`
	Currency  string     `json:"currency"` // fish | ldc | a 三方积分's name
	Amount    ldc.Amount `json:"amount_minor"`
	Count     int        `json:"count"`
	RequestID string     `json:"request_id"`
	Digest    string     `json:"digest"`
	ID        string     `json:"packet_id,omitempty"`
	Version   int        `json:"version,omitempty"`
	State     string     `json:"state"`
	OpenedAt  time.Time  `json:"opened_at,omitzero"`
	Problem   string     `json:"problem,omitempty"`
}

// sendBatch is one hb send, kept so that it can go on after a crash without
// anything being sent twice. It has no 口令 in it: a draft not made yet is
// made again from the file, if that still says the same.
type sendBatch struct {
	ID        string    `json:"id"`
	Created   time.Time `json:"created"`
	Origin    string    `json:"origin"`
	Profile   string    `json:"profile"`
	AccountID string    `json:"account_id"`
	Username  string    `json:"username"`
	File      string    `json:"file,omitempty"` // "" when it was all options
	DraftOnly bool      `json:"draft_only,omitempty"`
	Drip      bool      `json:"drip,omitempty"` // sent on Drip, which has no drafts: planned, opening, open or failed
	Rows      []sendRow `json:"rows"`
}

// link is a packet's page on the site it was sent on.
func (b *sendBatch) link(id string) string {
	if b.Drip {
		return drip.Link(id)
	}
	return packetLink(id)
}

// sendDir keeps the batches of one site, by its origin.
func sendDir(origin string) (string, error) {
	home, err := store.Home()
	if err != nil {
		return "", err
	}
	u, err := url.Parse(origin)
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "send", strings.NewReplacer(":", "_", "[", "", "]", "").Replace(u.Host)), nil
}

func (b *sendBatch) save() error {
	dir, err := sendDir(b.Origin)
	if err != nil {
		return err
	}
	return store.WriteJSON(filepath.Join(dir, b.ID+".json"), b)
}

var batchRe = regexp.MustCompile(`^[0-9]{6}-[0-9a-f]{6}$`)

func newBatchID(now time.Time) string {
	return now.Format("060102") + "-" + strings.ReplaceAll(lafish.NewRequestID(), "-", "")[:6]
}

func loadBatch(id string) (*sendBatch, error) { return loadBatchOf(lafish.Origin(), "hb send", id) }

// loadBatchOf reads a batch of a site; command is the one that lists them.
func loadBatchOf(origin, command, id string) (*sendBatch, error) {
	if !batchRe.MatchString(id) {
		return nil, fmt.Errorf("%q 不是批次号，用 %s status 看有哪些", oneLine(id), command)
	}
	dir, err := sendDir(origin)
	if err != nil {
		return nil, err
	}
	var b sendBatch
	if err := store.ReadJSON(filepath.Join(dir, id+".json"), &b); err != nil {
		return nil, err
	}
	if b.ID != id {
		return nil, fmt.Errorf("没有 %s 这个批次，用 %s status 看有哪些", id, command)
	}
	return &b, nil
}

func batches() ([]*sendBatch, error) { return batchesOf(lafish.Origin()) }

// batchesOf are all of a site's, the latest first.
func batchesOf(origin string) ([]*sendBatch, error) {
	dir, err := sendDir(origin)
	if err != nil {
		return nil, err
	}
	files, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	var out []*sendBatch
	for _, f := range files {
		id, ok := strings.CutSuffix(f.Name(), ".json")
		if !ok || !batchRe.MatchString(id) {
			continue
		}
		b, err := loadBatchOf(origin, "hb send", id)
		if err != nil {
			return nil, err // its money counts against the limits: not to be passed over
		}
		out = append(out, b)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Created.After(out[j].Created) })
	return out, err
}

// openedOn is what the account opened on a day through hb, by currency. One
// whose opening is in doubt counts.
func openedOn(origin, account string, day time.Time) (map[string]ldc.Amount, error) {
	all, err := batchesOf(origin)
	if err != nil {
		return nil, err
	}
	sum := map[string]ldc.Amount{}
	for _, b := range all {
		for _, r := range b.Rows {
			if b.AccountID == account && (r.State == sendOpen || r.State == sendOpening) && r.OpenedAt.Local().Format(time.DateOnly) == day.Local().Format(time.DateOnly) {
				sum[r.Currency] += r.Amount
			}
		}
	}
	return sum, nil
}

func (b *sendBatch) count(states ...string) (n int) {
	for _, r := range b.Rows {
		for _, s := range states {
			if r.State == s {
				n++
			}
		}
	}
	return n
}

// sendPause is between two openings, checkWait between two looks at a
// merchant the site is checking; tests shorten them.
var (
	sendPause = 2 * time.Second
	checkWait = 3 * time.Second
)

func pause(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

// sendProblem is what the site said, in its own words.
func sendProblem(err error) string {
	var ae *lafish.APIError
	if !errors.As(err, &ae) {
		return err.Error()
	}
	if is := ae.Issues(); len(is) > 0 {
		return oneLine(strings.Join(is, "；"))
	}
	if ae.Message != "" {
		return oneLine(ae.Message)
	}
	return ae.Error()
}

// aboutThePacket: the site refused this one packet, and may take the others.
func aboutThePacket(err error) bool {
	var ae *lafish.APIError
	return errors.As(err, &ae) && ae.Code == "INVALID_ACTIVITY"
}

// makeDrafts makes every draft not made yet. bodies are by row. A packet the
// site will not have is marked, and the rest go on; anything else stops it.
func (b *sendBatch) makeDrafts(ctx context.Context, ls lafishSession, bodies map[int]map[string]any, out io.Writer) error {
	for i := range b.Rows {
		r := &b.Rows[i]
		if r.State != sendPlanned && r.State != sendMaking {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		r.State = sendMaking
		if err := b.save(); err != nil {
			return err
		}
		made, err := ls.lf.CreatePacket(ctx, ls.s, r.RequestID, bodies[i])
		if inDoubt(err) && ctx.Err() == nil { // the same request: made once at most
			made, err = ls.lf.CreatePacket(ctx, ls.s, r.RequestID, bodies[i])
		}
		switch {
		case err == nil:
			r.State, r.ID, r.Version, r.Problem = sendDraft, made.ID, made.Version, ""
		case aboutThePacket(err):
			r.State, r.Problem = sendFailed, sendProblem(err)
		case inDoubt(err):
			_ = b.save()
			return fmt.Errorf("「%s」不知道建好没有：%w", oneLine(r.Title), err)
		default:
			r.State = sendPlanned // refused: nothing was made
			_ = b.save()
			return fmt.Errorf("「%s」没建成草稿：%s", oneLine(r.Title), sendProblem(err))
		}
		if err := b.save(); err != nil {
			return err
		}
		if r.State == sendFailed {
			fmt.Fprintf(out, "  第 %d 行「%s」lafish 不收：%s\n", r.Line, oneLine(r.Title), r.Problem)
		}
	}
	return nil
}

// openDrafts opens the drafts one by one, and stops at the first that will
// not: what holds one back, such as the balance, holds back the next.
func (b *sendBatch) openDrafts(ctx context.Context, ls lafishSession, wait time.Duration, out io.Writer) error {
	first := true
	for i := range b.Rows {
		r := &b.Rows[i]
		if r.State != sendDraft && r.State != sendOpening {
			continue
		}
		if !first {
			if err := pause(ctx, wait); err != nil {
				return err
			}
		}
		first = false
		if err := b.openOne(ctx, ls, r); err != nil {
			return err
		}
		fmt.Fprintf(out, "✓ %s  %s\n", oneLine(r.Title), packetLink(r.ID))
	}
	return nil
}

func (b *sendBatch) openOne(ctx context.Context, ls lafishSession, r *sendRow) error {
	doubt := r.State == sendOpening // an earlier request may have opened it
	r.State, r.OpenedAt = sendOpening, time.Now()
	if err := b.save(); err != nil {
		return err
	}
	var err error
	for try := 0; ; try++ {
		if doubt || try > 0 {
			// look before asking again: it may be open, or changed on the page
			var now lafish.ManagedPacket
			if now, err = ls.lf.OwnPacket(ctx, ls.s, r.ID); err != nil {
				break
			}
			if now.OpenedAt != "" {
				return b.opened(r, now)
			}
			doubt = false
			if now.Version != r.Version || now.ScheduledOpenAt != "" {
				err = errors.New("这个草稿在网页上改过了，请到网页上开放")
				break
			}
		}
		var p lafish.ManagedPacket
		p, err = ls.lf.OpenPacket(ctx, ls.s, r.ID, r.Version)
		if err == nil && p.OpenedAt != "" {
			return b.opened(r, p)
		}
		if err == nil {
			err = errors.New("lafish 收下了，但是红包没有开放")
			break
		}
		doubt = inDoubt(err)
		var ae *lafish.APIError
		checking := errors.As(err, &ae) && ae.Code == "MERCHANT_CREDENTIALS_CHECKING"
		if !(checking && try < 5 || doubt && try < 1) || pause(ctx, checkWait) != nil {
			break
		}
	}
	r.Problem = sendProblem(err)
	if !doubt { // refused: still a draft
		r.State, r.OpenedAt = sendDraft, time.Time{}
	}
	if serr := b.save(); serr != nil {
		return serr
	}
	if doubt {
		return fmt.Errorf("「%s」不知道开放了没有：%s", oneLine(r.Title), r.Problem)
	}
	return fmt.Errorf("「%s」没开放：%s", oneLine(r.Title), r.Problem)
}

func (b *sendBatch) opened(r *sendRow, p lafish.ManagedPacket) error {
	r.State, r.Problem = sendOpen, ""
	if t, err := time.Parse(time.RFC3339, p.OpenedAt); err == nil {
		r.OpenedAt = t
	}
	return b.save()
}

// resultJSON is what --json says of a batch.
func (b *sendBatch) resultJSON() any {
	type row struct {
		Line     int    `json:"line"`
		Title    string `json:"title"`
		State    string `json:"state"`
		Currency string `json:"currency"`
		Amount   string `json:"amount"`
		Count    int    `json:"count"`
		ID       string `json:"id,omitempty"`
		Link     string `json:"link,omitempty"`
		Problem  string `json:"problem,omitempty"`
	}
	rows := []row{}
	for _, r := range b.Rows {
		o := row{r.Line, r.Title, r.State, r.Currency, r.Amount.String(), r.Count, r.ID, "", r.Problem}
		if r.ID != "" {
			o.Link = b.link(r.ID)
		}
		rows = append(rows, o)
	}
	return map[string]any{"batch": b.ID, "origin": b.Origin, "username": b.Username, "created": b.Created, "packets": rows}
}
