package notification

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

const outboxKey = "notify.outbox.v1"
const outboxLimit = 1024
const outboxBytes = 8 << 20

// Payloads are encrypted; jobs carry channel IDs rather than stale credentials.
// Delivery is at-least-once: a crash after remote acceptance can cause a repeat.
type deliveryJob struct {
	ID, ChannelID, Payload string
	Attempt                int
	Next                   time.Time
	Explicit               bool
	// Fallback marks a copy sent to a backup channel; it is never passed on.
	Fallback bool `json:",omitempty"`
}

func (c *Channels) loadOutbox(ctx context.Context) ([]deliveryJob, error) {
	raw, ok, err := c.Store.Get(ctx, outboxKey)
	if err != nil {
		return nil, err
	}
	if !ok || raw == "" {
		return []deliveryJob{}, nil
	}
	var jobs []deliveryJob
	if len(raw) > outboxBytes || json.Unmarshal([]byte(raw), &jobs) != nil || len(jobs) > outboxLimit {
		return nil, errors.New("notification outbox is unreadable")
	}
	return jobs, nil
}
func (c *Channels) saveOutbox(ctx context.Context, jobs []deliveryJob) error {
	raw, err := json.Marshal(jobs)
	if err != nil {
		return err
	}
	if len(jobs) > outboxLimit || len(raw) > outboxBytes {
		return errors.New("notification queue is full")
	}
	return c.Store.SetMany(ctx, map[string]string{outboxKey: string(raw)})
}
func (c *Channels) wakeDelivery() {
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

func (c *Channels) enqueue(message Message) int {
	if c == nil || c.Store == nil {
		return 0
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	c.mu.Lock()
	channels, err := c.load(ctx)
	chosen := map[string]bool{}
	for _, id := range message.Channels {
		chosen[id] = true
	}
	var targets, quieted []Channel
	now := time.Now()
	for _, item := range channels {
		if item.Enabled && (len(chosen) > 0 && chosen[item.ID] || len(chosen) == 0 && subscribed(item, message.Kind)) && loudEnough(item, message.Level) {
			if admits(item, message, now) {
				targets = append(targets, item)
			} else {
				quieted = append(quieted, item)
			}
		}
	}
	var jobs []deliveryJob
	if err == nil {
		jobs, err = c.loadOutbox(ctx)
	}
	if err == nil && (len(message.Title) > 1024 || len(message.Text) > 32768) {
		err = errors.New("notification message exceeds delivery limit")
	}
	var payload string
	if err == nil && len(targets) > 0 {
		data, _ := json.Marshal(struct{ Kind, Title, Text, Level, Source, Link, Path string }{message.Kind, message.Title, message.Text, message.Level, message.Source, message.Link, message.Path})
		payload, err = c.seal(string(data))
	}
	newJobs := make([]deliveryJob, 0, len(targets))
	if err == nil && len(targets) > 0 {
		for _, item := range targets {
			newJobs = append(newJobs, deliveryJob{ID: newChannelID(), ChannelID: item.ID, Payload: payload, Explicit: len(chosen) > 0})
		}
		jobs = append(jobs, newJobs...)
		err = c.saveOutbox(ctx, jobs)
	}
	if err == nil {
		for _, job := range newJobs {
			if message.Done != nil {
				c.callbacks[job.ID] = message.Done
			}
		}
	}
	c.mu.Unlock()
	for _, item := range quieted {
		c.logDelivery(ctx, Delivery{ChannelID: item.ID, ChannelName: item.Name, Kind: message.Kind, Title: message.Title, Level: message.Level, Status: "skipped", Error: "quiet hours"})
	}
	if err != nil {
		for _, item := range targets {
			c.record(ctx, item.ID, err)
			if message.Done != nil {
				message.Done(item.ID, item.Name, err)
			}
		}
		return 0
	}
	if len(newJobs) > 0 {
		c.wakeDelivery()
	}
	return len(newJobs)
}

// Start drains persisted work, including expired claims left by a previous
// process. Idle polling is one small settings read per five seconds.
func (c *Channels) Start(ctx context.Context) {
	if c == nil || c.Store == nil {
		return
	}
	c.startOnce.Do(func() {
		go func() {
			timer := time.NewTicker(5 * time.Second)
			defer timer.Stop()
			for {
				c.dispatch(ctx)
				select {
				case <-ctx.Done():
					return
				case <-timer.C:
				case <-c.wake:
				}
			}
		}()
	})
}
func (c *Channels) dispatch(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}
	bounded, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	c.mu.Lock()
	jobs, err := c.loadOutbox(bounded)
	var claimed []deliveryJob
	if err == nil {
		for i := range jobs {
			if len(c.active)+len(claimed) >= 8 {
				break
			}
			if c.active[jobs[i].ID] || jobs[i].Next.After(time.Now()) {
				continue
			}
			jobs[i].Attempt++
			jobs[i].Next = time.Now().Add(time.Minute)
			claimed = append(claimed, jobs[i])
		}
	}
	if len(claimed) > 0 {
		err = c.saveOutbox(bounded, jobs)
	}
	if err == nil {
		for _, job := range claimed {
			c.active[job.ID] = true
		}
	}
	c.mu.Unlock()
	if err == nil {
		for _, job := range claimed {
			go c.deliver(ctx, job)
		}
	}
}
func (c *Channels) deliver(parent context.Context, job deliveryJob) {
	ctx, cancel := context.WithTimeout(parent, 20*time.Second)
	defer cancel()
	var message Message
	err := json.Unmarshal([]byte(c.open(job.Payload)), &message)
	var channel Channel
	terminal := err != nil
	skipped := false
	if err == nil {
		var items []Channel
		items, err = c.load(ctx)
		if err == nil {
			for _, item := range items {
				if item.ID == job.ChannelID {
					channel = item
					break
				}
			}
			if !channel.Enabled || !job.Explicit && !subscribed(channel, message.Kind) || !admits(channel, message, time.Now()) {
				err = errors.New("notification channel is no longer enabled for this event")
				terminal = true
			}
		}
	}
	if err == nil {
		err = c.send(ctx, channel, message)
	}
	// A repeat the SMS and voice guard held back is not a failure: no retry,
	// no fallback, and the channel keeps its last real outcome.
	if errors.Is(err, ErrPhoneRepeat) {
		err = nil
		skipped = true
	}
	finish, stop := context.WithTimeout(context.WithoutCancel(parent), 3*time.Second)
	defer stop()
	if !skipped {
		c.record(finish, job.ChannelID, err)
	}
	// The log keeps the outcome: sent, or failed once the retries are over.
	if err == nil || terminal || job.Attempt >= 4 {
		entry := Delivery{ChannelID: job.ChannelID, ChannelName: channel.Name, Kind: message.Kind, Title: message.Title, Level: message.Level, Status: "sent", Attempt: job.Attempt, Payload: job.Payload}
		if skipped {
			entry.Status, entry.Error = "skipped", ErrPhoneRepeat.Error()
		}
		if err != nil {
			entry.Status, entry.Error = "failed", err.Error()
		}
		c.logDelivery(finish, entry)
	}
	c.mu.Lock()
	jobs, loadErr := c.loadOutbox(finish)
	var callback func(string, string, error)
	if loadErr == nil {
		for i := range jobs {
			if jobs[i].ID != job.ID {
				continue
			}
			if err == nil || terminal || job.Attempt >= 4 {
				jobs = append(jobs[:i:i], jobs[i+1:]...)
			} else {
				delay := []time.Duration{2 * time.Second, 10 * time.Second, time.Minute}[min(job.Attempt-1, 2)]
				if c.retryDelay != nil {
					delay = c.retryDelay(job.Attempt)
				}
				jobs[i].Next = time.Now().Add(delay)
			}
			break
		}
		loadErr = c.saveOutbox(finish, jobs)
		if loadErr == nil && (err == nil || terminal || job.Attempt >= 4) {
			callback = c.callbacks[job.ID]
			delete(c.callbacks, job.ID)
		}
	}
	delete(c.active, job.ID)
	c.mu.Unlock()
	if err != nil && !terminal && job.Attempt >= 4 && !job.Fallback && message.Kind != "test" {
		c.toFallback(finish, message, channel, job.Explicit, err)
	}
	if callback != nil {
		callback(job.ChannelID, channel.Name, err)
	}
	if loadErr == nil && parent.Err() == nil {
		c.wakeDelivery()
	}
}

func (c *Channels) outboxSize(ctx context.Context) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	jobs, err := c.loadOutbox(ctx)
	if err != nil {
		return 0, fmt.Errorf("load notification queue: %w", err)
	}
	return len(jobs), nil
}
