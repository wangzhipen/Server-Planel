package notification

import (
	"context"
	"encoding/json"
	"fmt"
)

// toFallback hands a message that one channel finally failed to deliver to
// the backup channels (delivery plan 2.5), with the failing channel and its
// reason in front, so a broken robot address shows up as a warning on the
// backup channel instead of as silence. A backup channel that already gets
// this kind of message on its own is skipped: it has its own copy.
func (c *Channels) toFallback(ctx context.Context, message Message, failed Channel, explicit bool, sendErr error) int {
	if c == nil || c.Store == nil {
		return 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	channels, err := c.load(ctx)
	if err != nil {
		return 0
	}
	var targets []Channel
	for _, item := range channels {
		if !item.Enabled || !item.Fallback || item.ID == failed.ID || !explicit && subscribed(item, message.Kind) {
			continue
		}
		targets = append(targets, item)
	}
	if len(targets) == 0 {
		return 0
	}
	name := failed.Name
	if name == "" {
		name = failed.ID
	}
	copied := message
	copied.Title = truncate(fmt.Sprintf("[备用渠道 · %s 发送失败] %s", name, message.Title), 1000)
	copied.Text = truncate(fmt.Sprintf("通知渠道「%s」多次重试后仍未送达，原因：%s\nChannel %q could not deliver this message: %s\n\n%s", name, truncate(sendErr.Error(), 300), name, truncate(sendErr.Error(), 300), message.Text), 32000)
	data, _ := json.Marshal(struct{ Kind, Title, Text, Level, Source, Link, Path string }{copied.Kind, copied.Title, copied.Text, copied.Level, copied.Source, copied.Link, copied.Path})
	payload, err := c.seal(string(data))
	if err != nil {
		return 0
	}
	jobs, err := c.loadOutbox(ctx)
	if err != nil {
		return 0
	}
	for _, item := range targets {
		jobs = append(jobs, deliveryJob{ID: newChannelID(), ChannelID: item.ID, Payload: payload, Explicit: true, Fallback: true})
	}
	if c.saveOutbox(ctx, jobs) != nil {
		return 0
	}
	c.wakeDelivery()
	return len(targets)
}
