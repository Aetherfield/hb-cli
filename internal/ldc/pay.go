package ldc

import (
	"context"
	"fmt"
	"time"
)

// lookups is how long to wait before each query after an unclear answer.
var lookups = []time.Duration{0, time.Second, 3 * time.Second}

// settleAfter is how old a payment must be before "no such order" counts as
// proof that its first try made none: until then that request may still be on
// its way, or the query may have read a copy that is behind.
const settleAfter = 2 * time.Minute

// Send pays, or tries a payment in doubt again under its own number (again),
// which Credit takes only once. The record is on the disk before anything is
// sent, and is brought up to date after.
func (b *Book) Send(ctx context.Context, c *Client, r Record, again bool) (Record, error) {
	now := time.Now()
	if r.CreatedAt.IsZero() {
		r.CreatedAt = now
	}
	r.State, r.UpdatedAt, r.Message = StateUnknown, now, "还没有结果"
	if err := b.SaveRecord(r); err != nil {
		return r, fmt.Errorf("没能先记下这笔付款，所以没有发出：%w", err)
	}
	res := c.Pay(ctx, Payment{No: r.No, UserID: r.UserID, Username: r.Username, Amount: r.Amount, Remark: r.Remark})
	switch {
	case res.Kind == KindPaid:
	case res.Kind == KindRefused && !again:
	case res.Kind == KindRefused:
		// Credit checks the balance, the limit and the name before the number, so
		// this says nothing of the first try: only the order itself does.
		found := c.Query(ctx, r.No)
		if found.Kind != KindMissing || now.Sub(r.CreatedAt) < settleAfter {
			if found.Kind == KindMissing {
				found.Kind = KindUnknown
			}
			res = found
		}
	default:
		why := res.Message
		for _, d := range lookups {
			select {
			case <-ctx.Done():
			case <-time.After(d):
			}
			if res = c.Query(ctx, r.No); res.Kind == KindPaid || res.Kind == KindNotPaid || res.Kind == KindConflict || ctx.Err() != nil {
				break
			}
		}
		if res.Kind != KindPaid && res.Kind != KindNotPaid && res.Kind != KindConflict {
			res = Result{Kind: KindUnknown, Message: why}
		}
	}
	return b.settle(r, res)
}

// Refresh asks Credit what became of a payment.
func (b *Book) Refresh(ctx context.Context, c *Client, r Record) (Record, error) {
	res := c.Query(ctx, r.No)
	if res.Kind == KindRefused { // the query was, not the payment
		return r, fmt.Errorf("查不了：%s", res.Message)
	}
	if res.Kind == KindMissing || res.Kind == KindUnknown {
		if r.State != StateUnknown {
			return r, nil
		}
		res.Kind = KindUnknown
	}
	return b.settle(r, res)
}

// settle writes down what an answer proves.
func (b *Book) settle(r Record, res Result) (Record, error) {
	if (res.Kind == KindPaid || res.Kind == KindNotPaid) && res.Amount != r.Amount {
		res = Result{Kind: KindConflict, Message: fmt.Sprintf("Credit 里这个单号的数量是 %s，对不上", res.Amount)}
	}
	r.Message, r.UpdatedAt = res.Message, time.Now()
	switch res.Kind {
	case KindPaid:
		r.State, r.TradeNo = StatePaid, res.TradeNo
	case KindNotPaid:
		r.State, r.TradeNo = StateNotPaid, res.TradeNo
	case KindRefused:
		r.State = StateRefused
	default:
		r.State = StateUnknown
	}
	if err := b.SaveRecord(r); err != nil {
		return r, fmt.Errorf("这笔的结果是 %s（单号 %s），但没能记下来：%w", r.State, r.No, err)
	}
	return r, nil
}

// InDoubt finds a payment of the same amount to the same person whose outcome
// is not known: paying again could pay twice.
func (b *Book) InDoubt(clientID, userID string, a Amount) (*Record, error) {
	rs, err := b.Records()
	if err != nil {
		return nil, err
	}
	for _, r := range rs {
		if r.State == StateUnknown && r.ClientID == clientID && r.UserID == userID && r.Amount == a {
			return &r, nil
		}
	}
	return nil, nil
}

// SentOn adds up a day's payments, those in doubt included.
func (b *Book) SentOn(day time.Time) (Amount, error) {
	rs, err := b.Records()
	if err != nil {
		return 0, err
	}
	y, m, d := day.Date()
	var sum Amount
	for _, r := range rs {
		ry, rm, rd := r.CreatedAt.In(day.Location()).Date()
		if r.State != StateRefused && ry == y && rm == m && rd == d {
			sum += r.Amount
		}
	}
	return sum, nil
}
