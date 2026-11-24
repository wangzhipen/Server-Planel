package notification

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// Quiet hours, message templates, the delivery log and the Server酱 and
// Gotify channels.

var clock = regexp.MustCompile(`^([01]\d|2[0-3]):[0-5]\d$`)

// quiet reports whether now falls in the channel's quiet hours, when only
// critical messages go out. A range may cross midnight (22:00–07:00).
func quiet(item Channel, now time.Time) bool {
	if !clock.MatchString(item.QuietFrom) || !clock.MatchString(item.QuietTo) || item.QuietFrom == item.QuietTo {
		return false
	}
	if location, err := time.LoadLocation(item.QuietZone); err == nil && item.QuietZone != "" {
		now = now.In(location)
	}
	current := now.Format("15:04")
	if item.QuietFrom < item.QuietTo {
		return current >= item.QuietFrom && current < item.QuietTo
	}
	return current >= item.QuietFrom || current < item.QuietTo
}

func critical(level string) bool { return level == "critical" || level == "error" || level == "failed" }

// admits is every rule that decides whether a message goes to a channel
// now: its minimum level and its quiet hours.
func admits(item Channel, message Message, now time.Time) bool {
	return loudEnough(item, message.Level) && (!quiet(item, now) || critical(message.Level) || message.Kind == "test")
}

var templateField = regexp.MustCompile(`\{(title|text|level|kind|source|link|time)\}`)

// applyTemplate lays the message out with the channel's template: {title},
// {text}, {level}, {kind}, {source}, {link} and {time} are filled in.
func applyTemplate(item Channel, message Message, now time.Time) Message {
	if strings.TrimSpace(item.Template) == "" {
		return message
	}
	if location, err := time.LoadLocation(item.QuietZone); err == nil && item.QuietZone != "" {
		now = now.In(location)
	}
	values := map[string]string{"title": message.Title, "text": message.Text, "level": message.Level, "kind": message.Kind, "source": message.Source, "link": message.Link, "time": now.Format("2006-01-02 15:04:05")}
	message.Text = templateField.ReplaceAllStringFunc(item.Template, func(field string) string { return values[strings.Trim(field, "{}")] })
	return message
}

func validateExtras(item Channel) error {
	if (item.QuietFrom != "" || item.QuietTo != "") && (!clock.MatchString(item.QuietFrom) || !clock.MatchString(item.QuietTo)) {
		return fmt.Errorf("%w: quiet hours are HH:MM to HH:MM", ErrInvalid)
	}
	if item.QuietZone != "" {
		if _, err := time.LoadLocation(item.QuietZone); err != nil {
			return fmt.Errorf("%w: unknown time zone %s", ErrInvalid, item.QuietZone)
		}
	}
	if len(item.Template) > 2000 {
		return fmt.Errorf("%w: the template is too long", ErrInvalid)
	}
	return nil
}

// sendServerChan posts to Server酱 (sct.ftqq.com): the SendKey is the
// secret, and an optional URL points at a self-hosted server.
func (c *Channels) sendServerChan(ctx context.Context, item Channel, title, text string) error {
	key := strings.TrimSpace(c.open(item.Secret))
	base := strings.TrimRight(c.open(item.URL), "/")
	if base == "" {
		base = "https://sctapi.ftqq.com"
		// SendKeys of Server酱³ start with sctp<uid>t and have their own host.
		if match := regexp.MustCompile(`^sctp(\d+)t`).FindStringSubmatch(key); match != nil {
			base = "https://" + match[1] + ".push.ft07.com"
		}
	}
	return c.post(ctx, base+"/"+url.PathEscape(key)+".send", map[string]any{"title": truncate(title, 100), "desp": truncate(text, 30000)}, nil, func(reply map[string]any) error {
		if code, ok := reply["code"].(float64); ok && code != 0 {
			detail, _ := reply["message"].(string)
			return fmt.Errorf("receiver rejected the message (%v): %s", code, truncate(detail, 120))
		}
		return nil
	})
}

// sendGotify posts to a Gotify server; the application token is the secret.
func (c *Channels) sendGotify(ctx context.Context, item Channel, title string, message Message) error {
	priority := 4
	switch {
	case critical(message.Level):
		priority = 8
	case message.Level == "warning":
		priority = 6
	case message.Level == "success" || message.Level == "resolved":
		priority = 2
	}
	base := strings.TrimRight(c.open(item.URL), "/")
	return c.post(ctx, base+"/message", map[string]any{"title": title, "message": truncate(message.Text, 8000), "priority": priority}, map[string]string{"X-Gotify-Key": c.open(item.Secret)}, nil)
}

// Delivery is one entry of the delivery log.
type Delivery struct {
	ID          string `json:"id"`
	At          string `json:"at"`
	ChannelID   string `json:"channelId"`
	ChannelName string `json:"channelName"`
	Kind        string `json:"kind"`
	Title       string `json:"title"`
	Level       string `json:"level"`
	// Status: sent, failed (gave up), retrying, skipped (quiet hours).
	Status  string `json:"status"`
	Error   string `json:"error,omitempty"`
	Attempt int    `json:"attempt"`
	// Payload is the sealed message, kept so a failed one can be sent again.
	Payload string `json:"-"`
}

type storedDelivery struct {
	Delivery
	Payload string `json:"payload,omitempty"`
}

const deliveryLogKey = "notify.log.v1"
const deliveryLogLimit = 500

func (c *Channels) logDelivery(ctx context.Context, entry Delivery) {
	if c == nil || c.Store == nil {
		return
	}
	c.logMu.Lock()
	defer c.logMu.Unlock()
	entries := c.readLog(ctx)
	entry.ID = newChannelID()
	entry.At = time.Now().UTC().Format(time.RFC3339)
	entry.Error = truncate(entry.Error, 300)
	entry.Title = truncate(entry.Title, 300)
	// Only failures keep their message for a later resend.
	stored := storedDelivery{Delivery: entry}
	if entry.Status == "failed" {
		stored.Payload = entry.Payload
	}
	entries = append([]storedDelivery{stored}, entries...)
	if len(entries) > deliveryLogLimit {
		entries = entries[:deliveryLogLimit]
	}
	data, err := json.Marshal(entries)
	if err == nil {
		_ = c.Store.SetMany(ctx, map[string]string{deliveryLogKey: string(data)})
	}
}

func (c *Channels) readLog(ctx context.Context) []storedDelivery {
	raw, ok, err := c.Store.Get(ctx, deliveryLogKey)
	entries := []storedDelivery{}
	if err != nil || !ok || raw == "" {
		return entries
	}
	_ = json.Unmarshal([]byte(raw), &entries)
	return entries
}

// Deliveries is the delivery log, newest first.
func (c *Channels) Deliveries(ctx context.Context) []Delivery {
	out := []Delivery{}
	for _, entry := range c.readLog(ctx) {
		out = append(out, entry.Delivery)
	}
	return out
}

// Resend sends a failed delivery again to its channel, now.
func (c *Channels) Resend(ctx context.Context, id string) error {
	for _, entry := range c.readLog(ctx) {
		if entry.ID != id {
			continue
		}
		if entry.Payload == "" {
			return fmt.Errorf("%w: only failed messages can be sent again", ErrInvalid)
		}
		var message Message
		if err := json.Unmarshal([]byte(c.open(entry.Payload)), &message); err != nil {
			return fmt.Errorf("%w: the message can no longer be read", ErrInvalid)
		}
		message.Channels = []string{entry.ChannelID}
		if c.enqueue(message) == 0 {
			return fmt.Errorf("%w: the channel is missing or disabled", ErrInvalid)
		}
		return nil
	}
	return fmt.Errorf("%w: delivery not found", ErrInvalid)
}
