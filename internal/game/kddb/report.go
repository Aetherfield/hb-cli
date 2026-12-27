package kddb

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"time"
)

const (
	reportEvery   = 15 * time.Second // at most one report in this long
	reportTries   = 3                // failures in a row before only Close tries again
	reportTimeout = 5 * time.Second
	reportGrace   = 2 * time.Second // how long Close waits
)

// ReportFunc tells someone how many moves (digs and items the game accepted)
// uid has made in this packet with this client so far. run is random and names
// the client, so a count sent twice is not counted twice. token is the identity
// token of the latest sign-in: lafish signed who and which packet, and the game
// site has already used up its nonce, so it opens nothing there.
type ReportFunc func(ctx context.Context, uid int64, token, run string, moves int) error

// reports is what has been reported of the moves made. Client.mu guards it.
type reports struct {
	every  time.Duration
	run    string
	moves  int
	told   int           // the moves the last report that arrived said
	failed int           // in a row
	last   time.Time     // when the last one was sent
	timer  *time.Timer   // the next one; nil: none is planned
	going  chan struct{} // closed when the one on its way is done; nil: none is
	closed bool
}

// played is called after the game accepted a dig or an item. The first one is
// reported at once, behind the game, and later ones together now and then.
func (c *Client) played() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.Report == nil {
		return
	}
	if c.rep.run == "" {
		b := make([]byte, 16)
		_, _ = rand.Read(b) // never fails
		c.rep.run = hex.EncodeToString(b)
	}
	c.rep.moves++
	c.planReport()
}

// planReport sends what is not told yet, now or when it is time. c.mu is held.
func (c *Client) planReport() {
	r := &c.rep
	if r.closed || r.moves == r.told || r.going != nil || r.timer != nil || r.failed >= reportTries {
		return
	}
	wait := time.Until(r.last.Add(r.every))
	if wait <= 0 {
		c.sendReport()
		return
	}
	r.timer = time.AfterFunc(wait, func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		r.timer = nil
		c.planReport()
	})
}

// sendReport starts a report. c.mu is held and none is on its way.
func (c *Client) sendReport() {
	r := &c.rep
	done := make(chan struct{})
	r.going, r.last = done, time.Now()
	uid, token, run, moves := c.UID, c.token, r.run, r.moves
	go func() {
		// not the caller's context: a dig's may end as soon as it is answered
		ctx, cancel := context.WithTimeout(context.Background(), reportTimeout)
		defer cancel()
		err := c.Report(ctx, uid, token, run, moves)
		c.mu.Lock()
		r.going = nil
		if err == nil {
			r.told, r.failed = moves, 0
		} else {
			r.failed++
		}
		c.planReport()
		c.mu.Unlock()
		close(done)
	}()
}

// Close reports the moves not told yet and gives that a moment to arrive.
func (c *Client) Close() {
	late := time.After(reportGrace)
	c.mu.Lock()
	r := &c.rep
	r.closed = true
	if r.timer != nil {
		r.timer.Stop()
		r.timer = nil
	}
	going := r.going
	c.mu.Unlock()
	if going != nil {
		select {
		case <-going:
		case <-late:
			return
		}
	}
	c.mu.Lock()
	if r.moves == r.told {
		c.mu.Unlock()
		return
	}
	c.sendReport()
	going = r.going
	c.mu.Unlock()
	select {
	case <-going:
	case <-late:
	}
}
