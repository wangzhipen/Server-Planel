package notification

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"
)

// SMS and voice cost money per message, so two guards sit in front of
// them: the same alert reaches a channel's numbers at most once in ten
// minutes (a flapping check does not ring the phone twenty times), and the
// panel counts what each channel sent this month, shown on the channel so
// the bill is never a surprise.

const phoneRepeatWindow = 10 * time.Minute

// ErrPhoneRepeat means the same alert went to these numbers moments ago.
var ErrPhoneRepeat = errors.New("the same alert was sent to these numbers less than 10 minutes ago; skipped / 同一告警 10 分钟内已发送过，本次跳过")

type phoneLimiter struct {
	mu   sync.Mutex
	sent map[string]time.Time
}

func phoneAlertKey(item Channel, message Message) string {
	subject := strings.TrimSpace(message.EventID)
	if subject == "" {
		subject = strings.TrimSpace(message.Title)
	}
	return item.ID + "|" + strings.ToLower(message.Level) + "|" + subject
}

// allow reports whether the message may go out now and, if so, notes it.
// Tests always go out.
func (l *phoneLimiter) allow(item Channel, message Message, now time.Time) bool {
	if message.Kind == "test" {
		return true
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.sent == nil {
		l.sent = map[string]time.Time{}
	}
	for key, at := range l.sent {
		if now.Sub(at) >= phoneRepeatWindow {
			delete(l.sent, key)
		}
	}
	key := phoneAlertKey(item, message)
	if at, ok := l.sent[key]; ok && now.Sub(at) < phoneRepeatWindow {
		return false
	}
	l.sent[key] = now
	return true
}

// forget lets a message that failed to go out be tried again at once.
func (l *phoneLimiter) forget(item Channel, message Message) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.sent, phoneAlertKey(item, message))
}

func phoneCountKey(now time.Time) string {
	return "notification.phone.sent." + now.UTC().Format("2006-01")
}

// countPhone adds the messages a send cost (one per number) to the
// channel's count for this month.
func (c *Channels) countPhone(ctx context.Context, item Channel, now time.Time) {
	if c == nil || c.Store == nil || len(item.Phones) == 0 {
		return
	}
	c.countMu.Lock()
	defer c.countMu.Unlock()
	counts := c.phoneCounts(ctx, now)
	counts[item.ID] += len(item.Phones)
	raw, err := json.Marshal(counts)
	if err == nil {
		_ = c.Store.SetMany(context.WithoutCancel(ctx), map[string]string{phoneCountKey(now): string(raw)})
	}
}

// phoneCounts is this month's messages per SMS or voice channel.
func (c *Channels) phoneCounts(ctx context.Context, now time.Time) map[string]int {
	counts := map[string]int{}
	if c == nil || c.Store == nil {
		return counts
	}
	if raw, ok, err := c.Store.Get(ctx, phoneCountKey(now)); err == nil && ok && raw != "" {
		_ = json.Unmarshal([]byte(raw), &counts)
	}
	return counts
}
