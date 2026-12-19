package cmd

import (
	"context"
	"fmt"
	"sync"

	"hb/internal/notify"
	"hb/internal/provider/lafish"
)

// Notifications of hb watch (--notify).

const (
	notifyOff    = "off"
	notifyManual = "manual" // only what the person has to do themselves
	notifyAll    = "all"    // and what hb claimed or registered for

	// maxNotices is how many packets one look at the square may notify of one
	// by one; the rest are counted in a single notice.
	maxNotices = 3
)

func validNotify(mode string) error {
	switch mode {
	case notifyOff, notifyManual, notifyAll:
		return nil
	}
	return fmt.Errorf("通知只能是 %s、%s 或 %s，不能是 %q", notifyOff, notifyManual, notifyAll, sanitizeText(mode, 20))
}

// noticer sends notifications behind the watcher, which must not wait for
// them: showing one can take a second, and a push service can hang. Each outlet
// has its own queue, so one does not hold up another.
type noticer struct {
	mode    string
	started bool // past the first look, whose packets were there already
	count   int  // packets in this look
	queues  []chan notify.Message
	done    sync.WaitGroup

	mu   sync.Mutex
	errs []error // the first failure of each outlet, until said
}

func newNoticer(ctx context.Context, mode string, outlets ...outlet) *noticer {
	n := &noticer{mode: mode}
	for _, o := range outlets {
		queue := make(chan notify.Message, 16)
		n.queues = append(n.queues, queue)
		n.done.Go(func() {
			failed := false
			for m := range queue {
				if ctx.Err() != nil {
					continue
				}
				if err := o.send(ctx, m); err != nil && ctx.Err() == nil && !failed {
					failed = true
					n.mu.Lock()
					n.errs = append(n.errs, fmt.Errorf("%s 发不出去：%w", o.name, err))
					n.mu.Unlock()
				}
			}
		})
	}
	return n
}

func (n *noticer) put(m notify.Message) {
	for _, queue := range n.queues {
		select {
		case queue <- m:
		default: // far behind: the terminal still says it
		}
	}
}

// packet notifies of one packet, or counts it towards the notice of the round.
func (n *noticer) packet(c lafish.DiscoveryCard, what string) {
	n.count++
	if !n.started || n.count > maxNotices {
		return
	}
	body := what
	if sum := cardSummary(c); sum != "" {
		body += " · " + sum
	}
	n.put(notify.Message{
		Title: "hb · " + sanitizeText(c.Title, 60),
		Body:  body + "\n来自 @" + sanitizeText(c.Author.Username, 40),
		Link:  c.Link(),
	})
}

// endRound sends the notice for the packets not shown one by one, and returns
// the failures not said yet.
func (n *noticer) endRound() []error {
	switch {
	case !n.started && n.count > 0:
		n.put(notify.Message{Title: "hb watch 开始了", Body: fmt.Sprintf("广场上现有 %d 个要你自己处理的红包", n.count), Link: lafish.Origin()})
	case n.count > maxNotices:
		n.put(notify.Message{Title: "hb watch", Body: fmt.Sprintf("还有 %d 个新红包，到终端里看", n.count-maxNotices), Link: lafish.Origin()})
	}
	n.started, n.count = true, 0
	n.mu.Lock()
	defer n.mu.Unlock()
	errs := n.errs
	n.errs = nil
	return errs
}

// close waits for what is queued (nothing more, once the context is over).
func (n *noticer) close() {
	for _, queue := range n.queues {
		close(queue)
	}
	n.done.Wait()
}

// noticeManual is for a packet the person has to handle. Their own packets and
// those they are not in scope for are not worth a pop-up.
func (w *watcher) noticeManual(c lafish.DiscoveryCard, what string) {
	if w.notices == nil || !c.ScopeAllows(w.viewer) || c.Author.ID != "" && c.Author.ID == w.viewer.ID {
		return
	}
	w.notices.packet(c, what)
}

// noticeDone is for what hb did itself. It does not count towards the round:
// the space between claims keeps these apart.
func (w *watcher) noticeDone(c lafish.DiscoveryCard, what string) {
	if w.notices == nil || w.notices.mode != notifyAll {
		return
	}
	w.notices.put(notify.Message{Title: "hb · " + what, Body: "来自 @" + sanitizeText(c.Author.Username, 40) + "\n" + sanitizeText(c.Title, 60), Link: c.Link()})
}

func (w *watcher) endNoticeRound() {
	if w.notices == nil {
		return
	}
	for _, err := range w.notices.endRound() {
		w.emitWarn("notify_error", sanitizeText(err.Error(), 200)+"（继续盯，终端里照常提醒）")
	}
}
