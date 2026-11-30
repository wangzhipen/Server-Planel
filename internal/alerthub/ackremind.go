package alerthub

import (
	"context"
	"fmt"
	"log"
	"strings"
	"time"
)

// Acknowledging says "I am on it", not "never tell me again". How long an
// acknowledged alert may stay unresolved before it is brought up again, and
// then every so often; a silence or ignoring the cause stops it for good.
const (
	ackRemindCritical = 3 * 24 * time.Hour
	ackRemindWarning  = 7 * 24 * time.Hour
	// ackRemindGap keeps the reminders to one message a day.
	ackRemindGap = 24 * time.Hour
)

// remindAcknowledged sends one message about the acknowledged alerts that
// are still firing long after, and returns how many it named.
func (h *Hub) remindAcknowledged(ctx context.Context, now time.Time) int {
	if h == nil || h.Store == nil || h.Send == nil {
		return 0
	}
	events, _, err := h.Store.ListEvents(ctx, Filter{State: Firing, TopLevel: true, Limit: 500})
	if err != nil {
		return 0
	}
	due, level := []Event{}, Warning
	for _, event := range events {
		if event.AckAt == nil || event.Silenced != "" || event.Suppressed != "" || event.Level == Info {
			continue
		}
		last := *event.AckAt
		if event.NotifiedAt != nil && event.NotifiedAt.After(last) {
			last = *event.NotifiedAt
			// Told after it was acknowledged: an earlier reminder, or it got worse.
			if now.Sub(last) < ackRemindGap {
				return 0
			}
		}
		after := ackRemindWarning
		if event.Level == Critical {
			after = ackRemindCritical
		}
		if now.Sub(last) < after {
			continue
		}
		if event.HostID != "" && h.Ignore != nil && h.Ignore(event.HostID) {
			continue
		}
		if event.Level == Critical {
			level = Critical
		}
		due = append(due, event)
	}
	if len(due) == 0 || h.Quiet != nil && h.Quiet(level, now) {
		return 0
	}
	lines := []string{"下面的告警确认过，但一直没有恢复。处理不了的可以设置静默，或在来源处忽略。", "These alerts were acknowledged and never resolved. Silence them, or ignore the cause, if nothing is to be done.", ""}
	for index, event := range due {
		if index == 20 {
			lines = append(lines, fmt.Sprintf("… 另有 %d 条 / %d more", len(due)-20, len(due)-20))
			break
		}
		lines = append(lines, fmt.Sprintf("• [%s] %s（%s 起 / since）", event.Level, digestLine.ReplaceAllString(event.Title, " "), event.FirstAt.UTC().Format("2006-01-02")))
	}
	title := fmt.Sprintf("%d 条已确认的告警仍未解决 / %d acknowledged alerts still unresolved", len(due), len(due))
	if h.Send(Message{Kind: "alert.firing", Level: level, Title: title, Text: strings.Join(lines, "\n")}) == 0 {
		return 0
	}
	for _, event := range due {
		h.reminded(ctx, event.ID, event.Source, event.Key, now)
	}
	return len(due)
}

func (h *Hub) reminded(ctx context.Context, id, source, key string, at time.Time) {
	defer h.lockKey(source + "\x00" + key)()
	event, err := h.Store.GetEvent(ctx, id)
	if err != nil {
		return
	}
	event.NotifiedAt = &at
	if err := h.Store.SaveEvent(ctx, event); err != nil {
		log.Printf("alert hub: save: %v", err)
	}
}
