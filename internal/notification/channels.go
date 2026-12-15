package notification

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/mail"
	"net/smtp"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/netguard"
	"unicode/utf8"
)

// External notification channels: DingTalk / WeCom / Feishu group robots,
// Telegram bots, Bark (iOS push), ntfy topics, e-mail over SMTP, and a
// generic HTTP(S) webhook. Configured by admins; secrets (robot URLs carry
// their token, the Telegram bot token, the ntfy access token) are sealed at
// rest.

const channelsKey = "notify.channels"

// Event kinds a channel can subscribe to.
const (
	EventTaskFailed    = "task.failed"
	EventTaskSucceeded = "task.success"
	EventAlertFiring   = "alert.firing"
	EventAlertResolved = "alert.resolved"
	EventSecurity      = "security"
	EventProbe         = "probe"
	EventAI            = "ai"
)

// EventKinds lists every subscribable kind, in display order.
var EventKinds = []string{EventTaskFailed, EventTaskSucceeded, EventAlertFiring, EventAlertResolved, EventSecurity, EventProbe, EventAI}

// Channel is one destination. URL, Secret and SMTPPassword are sealed when
// stored and never returned to the browser.
type Channel struct {
	ID           string   `json:"id"`
	Type         string   `json:"type"`
	Name         string   `json:"name"`
	Enabled      bool     `json:"enabled"`
	Events       []string `json:"events"`
	URL          string   `json:"url,omitempty"`
	Secret       string   `json:"secret,omitempty"`
	SMTPHost     string   `json:"smtpHost,omitempty"`
	SMTPPort     int      `json:"smtpPort,omitempty"`
	SMTPUser     string   `json:"smtpUser,omitempty"`
	SMTPPassword string   `json:"smtpPassword,omitempty"`
	SMTPSecurity string   `json:"smtpSecurity,omitempty"`
	From         string   `json:"from,omitempty"`
	To           []string `json:"to,omitempty"`
	// ChatID is the Telegram chat (user, group or @channel) to post to.
	ChatID string `json:"chatId,omitempty"`
	// AckButton adds an "acknowledge" button to Telegram alerts; a press
	// in the chat acknowledges the alert in the panel.
	AckButton bool `json:"ackButton,omitempty"`
	// SMS and voice channels (cloudmsg.go): Provider is aliyun or tencent,
	// Secret holds the AccessKey secret.
	Provider     string   `json:"provider,omitempty"`
	AccessKeyID  string   `json:"accessKeyId,omitempty"`
	SignName     string   `json:"signName,omitempty"`
	TemplateID   string   `json:"templateId,omitempty"`
	AppID        string   `json:"appId,omitempty"`
	Region       string   `json:"region,omitempty"`
	CallerNumber string   `json:"callerNumber,omitempty"`
	Phones       []string `json:"phones,omitempty"`
	// MinLevel keeps lower messages off this channel: "warning" or
	// "critical" (empty: everything it subscribes to). Recoveries always
	// pass, so a problem it heard of is also heard resolved.
	MinLevel string `json:"minLevel,omitempty"`
	// QuietFrom and QuietTo ("22:00", "07:00") are quiet hours in
	// QuietZone (an IANA zone such as Asia/Shanghai): only critical
	// messages go out then.
	QuietFrom string `json:"quietFrom,omitempty"`
	QuietTo   string `json:"quietTo,omitempty"`
	QuietZone string `json:"quietZone,omitempty"`
	// Template lays out the message text; see applyTemplate.
	Template string `json:"template,omitempty"`
	// Fallback marks a backup channel: when another channel finally fails
	// to deliver a message, the message comes here with the reason, so a
	// mistyped robot address does not silence every alert.
	Fallback bool `json:"fallback,omitempty"`
	// FailStreak counts deliveries that failed in a row (0 after a success).
	FailStreak int    `json:"failStreak,omitempty"`
	LastStatus string `json:"lastStatus,omitempty"`
	LastError  string `json:"lastError,omitempty"`
	LastAt     string `json:"lastAt,omitempty"`
}

// PublicChannel is the browser view: secrets replaced by presence flags.
type PublicChannel struct {
	Channel
	URLHint         string `json:"urlHint,omitempty"`
	HasURL          bool   `json:"hasUrl"`
	HasSecret       bool   `json:"hasSecret"`
	HasSMTPPassword bool   `json:"hasSmtpPassword"`
	// AckError is why the panel cannot read this Telegram channel's button
	// presses (a webhook on the bot, for one).
	AckError string `json:"ackError,omitempty"`
	// MonthSent is how many SMS or calls (one per number) the channel sent
	// this calendar month (UTC).
	MonthSent int `json:"monthSent,omitempty"`
}

// Message is one notification.
type Message struct {
	Kind  string
	Title string
	Text  string
	Level string
	// Source is the alert hub's source (monitor, probe, k8s…) and Link
	// where the alert opens in the panel; mail uses them for its diagnosis
	// and button.
	Source string
	Link   string
	// Path is the panel path the message is about ("/ai?waiting=…"); push
	// opens it when Link is empty because no public address is set.
	Path string
	// EventID is the alert centre event, for channels that can
	// acknowledge it (Telegram's button).
	EventID string
	// Channels sends to these channels only (enabled ones, whatever their
	// subscriptions); empty means every channel subscribed to Kind.
	Channels []string
	// Done, when set, hears every delivery's outcome.
	Done func(id, name string, err error)
}

// Sealer protects channel secrets at rest.
type Sealer struct {
	Seal func(string) (string, error)
	Open func(string) (string, error)
}

// Channels stores and dispatches external notifications.
type Channels struct {
	Store      SettingStore
	Sealer     Sealer
	Client     *http.Client
	mu         sync.Mutex
	logMu      sync.Mutex
	vapidMu    sync.Mutex
	wake       chan struct{}
	startOnce  sync.Once
	active     map[string]bool
	callbacks  map[string]func(string, string, error)
	// ackErrors is why a Telegram channel's button presses cannot be read.
	ackErrors map[string]string
	ackMu     sync.Mutex
	// phones keeps one alert from ringing the same numbers twice in ten
	// minutes; countMu guards the monthly SMS and voice count.
	phones  phoneLimiter
	countMu sync.Mutex
	retryDelay func(int) time.Duration
}

func NewChannels(store SettingStore, sealer Sealer) *Channels {
	return &Channels{Store: store, Sealer: sealer, wake: make(chan struct{}, 1), active: map[string]bool{}, callbacks: map[string]func(string, string, error){}}
}

var errChannels = errors.New("notification channels unavailable")

func (c *Channels) seal(value string) (string, error) {
	if value == "" {
		return "", nil
	}
	if c.Sealer.Seal == nil {
		return "", errors.New("secret encryption is unavailable")
	}
	sealed, err := c.Sealer.Seal(value)
	return "sealed:" + sealed, err
}

func (c *Channels) open(value string) string {
	if !strings.HasPrefix(value, "sealed:") || c.Sealer.Open == nil {
		return ""
	}
	plain, err := c.Sealer.Open(strings.TrimPrefix(value, "sealed:"))
	if err != nil {
		return ""
	}
	return plain
}

func (c *Channels) load(ctx context.Context) ([]Channel, error) {
	if c == nil || c.Store == nil {
		return nil, errChannels
	}
	raw, ok, err := c.Store.Get(ctx, channelsKey)
	if err != nil || !ok || raw == "" {
		return []Channel{}, err
	}
	items := []Channel{}
	if err := json.Unmarshal([]byte(raw), &items); err != nil {
		return nil, fmt.Errorf("%w: stored channels are unreadable", ErrInvalid)
	}
	return items, nil
}

func (c *Channels) save(ctx context.Context, items []Channel) error {
	raw, err := json.Marshal(items)
	if err != nil {
		return err
	}
	return c.Store.SetMany(ctx, map[string]string{channelsKey: string(raw)})
}

// List returns the channels without secrets.
func (c *Channels) List(ctx context.Context) ([]PublicChannel, error) {
	items, err := c.load(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]PublicChannel, 0, len(items))
	counts := c.phoneCounts(ctx, time.Now())
	for _, item := range items {
		public := PublicChannel{Channel: item, HasURL: item.URL != "", HasSecret: item.Secret != "", HasSMTPPassword: item.SMTPPassword != "", AckError: c.ackError(item.ID), MonthSent: counts[item.ID]}
		if plain := c.open(item.URL); plain != "" {
			if parsed, err := url.Parse(plain); err == nil {
				public.URLHint = parsed.Scheme + "://" + parsed.Host + parsed.EscapedPath()
				if len(public.URLHint) > 60 {
					public.URLHint = public.URLHint[:60] + "…"
				}
			}
		}
		public.URL, public.Secret, public.SMTPPassword = "", "", ""
		out = append(out, public)
	}
	return out, nil
}

// Replace stores the full channel list. Empty secret fields keep the stored
// value of the channel with the same id, so the browser never needs them.
func (c *Channels) Replace(ctx context.Context, incoming []Channel) ([]PublicChannel, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(incoming) > 20 {
		return nil, fmt.Errorf("%w: at most 20 channels", ErrInvalid)
	}
	current, err := c.load(ctx)
	if err != nil {
		return nil, err
	}
	previous := map[string]Channel{}
	for _, item := range current {
		previous[item.ID] = item
	}
	next := make([]Channel, 0, len(incoming))
	for _, item := range incoming {
		old, known := previous[item.ID]
		if !known || item.ID == "" {
			item.ID = newChannelID()
		}
		item.Name = strings.TrimSpace(item.Name)
		item.Type = strings.TrimSpace(item.Type)
		events := []string{}
		for _, kind := range item.Events {
			for _, valid := range EventKinds {
				if kind == valid {
					events = append(events, kind)
				}
			}
		}
		item.Events = events
		if item.MinLevel != "warning" && item.MinLevel != "critical" {
			item.MinLevel = ""
		}
		// A channel sent somewhere else is untested again: its old outcome
		// says nothing about the new address.
		moved := !known || item.Type != old.Type || item.ChatID != old.ChatID || item.SMTPHost != old.SMTPHost || item.SMTPPort != old.SMTPPort || item.SMTPUser != old.SMTPUser || item.SMTPSecurity != old.SMTPSecurity || item.From != old.From || strings.Join(item.To, ",") != strings.Join(old.To, ",") || item.Provider != old.Provider || item.AccessKeyID != old.AccessKeyID || strings.Join(item.Phones, ",") != strings.Join(old.Phones, ",")
		for _, field := range []struct {
			value *string
			old   string
		}{{&item.URL, old.URL}, {&item.Secret, old.Secret}, {&item.SMTPPassword, old.SMTPPassword}} {
			if strings.TrimSpace(*field.value) == "" {
				*field.value = field.old
				continue
			}
			moved = true
			sealed, err := c.seal(strings.TrimSpace(*field.value))
			if err != nil {
				return nil, err
			}
			*field.value = sealed
		}
		item.LastStatus, item.LastError, item.LastAt, item.FailStreak = old.LastStatus, old.LastError, old.LastAt, old.FailStreak
		if moved {
			item.LastStatus, item.LastError, item.LastAt, item.FailStreak = "", "", "", 0
		}
		if err := c.validate(item); err != nil {
			return nil, err
		}
		if err := validateExtras(item); err != nil {
			return nil, err
		}
		next = append(next, item)
	}
	if err := c.save(ctx, next); err != nil {
		return nil, err
	}
	return c.List(ctx)
}

func newChannelID() string {
	raw := make([]byte, 6)
	_, _ = rand.Read(raw)
	return "ch-" + hex.EncodeToString(raw)
}

func (c *Channels) validate(item Channel) error {
	if item.Name == "" || len(item.Name) > 64 {
		return fmt.Errorf("%w: channel name is required", ErrInvalid)
	}
	switch item.Type {
	case "dingtalk", "wecom", "feishu", "webhook", "slack", "discord", "teams":
		plain := c.open(item.URL)
		if plain == "" {
			return fmt.Errorf("%w: %s needs a URL", ErrInvalid, item.Name)
		}
		urlKind := item.Type
		if urlKind == "slack" || urlKind == "discord" || urlKind == "teams" {
			urlKind = "webhook"
		}
		return validateChannelURL(urlKind, plain)
	case "pagerduty":
		if strings.TrimSpace(c.open(item.Secret)) == "" {
			return fmt.Errorf("%w: %s needs a PagerDuty routing key", ErrInvalid, item.Name)
		}
		if plain := c.open(item.URL); plain != "" {
			return validateChannelURL("webhook", plain)
		}
		return nil
	case "telegram":
		if c.open(item.Secret) == "" || strings.TrimSpace(item.ChatID) == "" || len(item.ChatID) > 128 {
			return fmt.Errorf("%w: %s needs a bot token and a chat ID", ErrInvalid, item.Name)
		}
		if plain := c.open(item.URL); plain != "" {
			return validateChannelURL("webhook", plain)
		}
		return nil
	case "bark", "ntfy":
		plain := c.open(item.URL)
		if plain == "" {
			return fmt.Errorf("%w: %s needs a URL", ErrInvalid, item.Name)
		}
		if err := validateChannelURL("webhook", plain); err != nil {
			return err
		}
		if item.Type == "ntfy" {
			if _, _, err := ntfyTopic(plain); err != nil {
				return err
			}
		}
		return nil
	case "serverchan":
		if strings.TrimSpace(c.open(item.Secret)) == "" {
			return fmt.Errorf("%w: %s needs a SendKey", ErrInvalid, item.Name)
		}
		if plain := c.open(item.URL); plain != "" {
			return validateChannelURL("webhook", plain)
		}
		return nil
	case "gotify":
		plain := c.open(item.URL)
		if plain == "" || c.open(item.Secret) == "" {
			return fmt.Errorf("%w: %s needs a server URL and an application token", ErrInvalid, item.Name)
		}
		return validateChannelURL("webhook", plain)
	case "sms", "voice":
		if c.open(item.Secret) == "" {
			return fmt.Errorf("%w: %s needs an AccessKey secret", ErrInvalid, item.Name)
		}
		if plain := c.open(item.URL); plain != "" {
			if err := validateChannelURL("webhook", plain); err != nil {
				return err
			}
		}
		return validatePhoneChannel(item)
	case "webpush":
		if err := validatePushEndpoint(c.open(item.URL)); err != nil {
			return err
		}
		_, _, err := pushKeys(c.open(item.Secret))
		return err
	case "email":
		if strings.TrimSpace(item.SMTPHost) == "" || item.SMTPPort <= 0 || item.SMTPPort > 65535 {
			return fmt.Errorf("%w: %s needs an SMTP host and port", ErrInvalid, item.Name)
		}
		if _, err := mail.ParseAddress(item.From); err != nil {
			return fmt.Errorf("%w: invalid sender address", ErrInvalid)
		}
		if len(item.To) == 0 || len(item.To) > 20 {
			return fmt.Errorf("%w: 1 to 20 recipients", ErrInvalid)
		}
		for _, to := range item.To {
			if _, err := mail.ParseAddress(to); err != nil {
				return fmt.Errorf("%w: invalid recipient %q", ErrInvalid, to)
			}
		}
		switch item.SMTPSecurity {
		case "", "starttls", "tls", "none":
		default:
			return fmt.Errorf("%w: smtpSecurity must be starttls, tls or none", ErrInvalid)
		}
		return nil
	}
	return fmt.Errorf("%w: unknown channel type %q", ErrInvalid, item.Type)
}

func validateChannelURL(kind, raw string) error {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" || parsed.User != nil || len(raw) > 1024 {
		return fmt.Errorf("%w: invalid URL", ErrInvalid)
	}
	want := map[string]string{"dingtalk": "oapi.dingtalk.com", "wecom": "qyapi.weixin.qq.com", "feishu": "open.feishu.cn"}[kind]
	if want != "" {
		if parsed.Scheme != "https" || !strings.EqualFold(parsed.Hostname(), want) {
			return fmt.Errorf("%w: %s robot URLs must start with https://%s/", ErrInvalid, kind, want)
		}
		return nil
	}
	if parsed.Scheme != "https" && parsed.Scheme != "http" {
		return fmt.Errorf("%w: webhook URL must be http or https", ErrInvalid)
	}
	return nil
}

// safeDialer refuses link-local and unspecified targets (cloud metadata).
func safeDialer() *net.Dialer {
	// Webhooks may point at the LAN (a self-hosted chat server); metadata
	// addresses are never reached.
	return netguard.Dialer(5*time.Second, true)
}

func (c *Channels) httpClient() *http.Client {
	if c.Client != nil {
		return c.Client
	}
	return &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{Proxy: http.ProxyFromEnvironment, DialContext: safeDialer().DialContext, TLSHandshakeTimeout: 5 * time.Second}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

// Notify sends message to every enabled channel subscribed to its kind (or
// to the channels it names) and returns how many it went to. It returns
// immediately; delivery runs on a small bounded worker pool.
func (c *Channels) Notify(message Message) int {
	return c.enqueue(message)
}

func subscribed(item Channel, kind string) bool {
	for _, event := range item.Events {
		if event == kind {
			return true
		}
	}
	return false
}

// Test sends a test message to one channel synchronously.
func (c *Channels) Test(ctx context.Context, id string) error {
	items, err := c.load(ctx)
	if err != nil {
		return err
	}
	for _, item := range items {
		if item.ID == id {
			message := Message{Kind: "test", Title: "Server Panel 通知测试", Text: "这是一条测试消息，说明通知渠道配置正确。\nThis is a test message from Server Panel.", Level: "info"}
			err := c.send(ctx, item, message)
			c.record(ctx, id, err)
			entry := Delivery{ChannelID: id, ChannelName: item.Name, Kind: message.Kind, Title: message.Title, Level: message.Level, Status: "sent", Attempt: 1}
			if err != nil {
				entry.Status, entry.Error = "failed", err.Error()
			}
			c.logDelivery(ctx, entry)
			return err
		}
	}
	return fmt.Errorf("%w: channel not found", ErrInvalid)
}

func (c *Channels) record(ctx context.Context, id string, sendErr error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	items, err := c.load(ctx)
	if err != nil {
		return
	}
	for i := range items {
		if items[i].ID == id {
			items[i].LastAt = time.Now().UTC().Format(time.RFC3339)
			streak := items[i].FailStreak
			items[i].LastStatus, items[i].LastError, items[i].FailStreak = "success", "", 0
			if sendErr != nil {
				items[i].LastStatus, items[i].LastError, items[i].FailStreak = "failed", truncate(sendErr.Error(), 200), streak+1
			}
		}
	}
	_ = c.save(ctx, items)
}

func truncate(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	// Cut on a character boundary: half a Chinese character is invalid
	// UTF-8, which PostgreSQL refuses to store.
	for limit > 0 && !utf8.RuneStart(value[limit]) {
		limit--
	}
	return value[:limit]
}

// loudEnough reports whether a message of this level may go to a channel
// with a minimum level.
func loudEnough(item Channel, level string) bool {
	rank := func(value string) int {
		switch value {
		case "critical", "error", "failed":
			return 3
		case "warning":
			return 2
		}
		return 1
	}
	if item.MinLevel == "" || level == "resolved" || level == "success" {
		return true
	}
	return rank(level) >= rank(item.MinLevel)
}

func levelMark(level string) string {
	switch level {
	case "critical", "error", "failed":
		return "🔴"
	case "warning":
		return "🟠"
	case "success", "resolved":
		return "🟢"
	}
	return "🔵"
}

func (c *Channels) send(ctx context.Context, item Channel, message Message) error {
	message = applyTemplate(item, message, time.Now())
	title := levelMark(message.Level) + " " + message.Title
	switch item.Type {
	case "dingtalk":
		target := c.open(item.URL)
		if secret := c.open(item.Secret); secret != "" {
			stamp := strconv.FormatInt(time.Now().UnixMilli(), 10)
			mac := hmac.New(sha256.New, []byte(secret))
			mac.Write([]byte(stamp + "\n" + secret))
			target += "&timestamp=" + stamp + "&sign=" + url.QueryEscape(base64.StdEncoding.EncodeToString(mac.Sum(nil)))
		}
		return c.postJSON(ctx, target, map[string]any{"msgtype": "markdown", "markdown": map[string]string{"title": message.Title, "text": "### " + title + "\n\n" + strings.ReplaceAll(message.Text, "\n", "\n\n")}}, "errcode")
	case "wecom":
		return c.postJSON(ctx, c.open(item.URL), map[string]any{"msgtype": "markdown", "markdown": map[string]string{"content": "**" + title + "**\n" + message.Text}}, "errcode")
	case "feishu":
		body := map[string]any{"msg_type": "text", "content": map[string]string{"text": title + "\n" + message.Text}}
		if secret := c.open(item.Secret); secret != "" {
			stamp := strconv.FormatInt(time.Now().Unix(), 10)
			mac := hmac.New(sha256.New, []byte(stamp+"\n"+secret))
			body["timestamp"], body["sign"] = stamp, base64.StdEncoding.EncodeToString(mac.Sum(nil))
		}
		return c.postJSON(ctx, c.open(item.URL), body, "code")
	case "webhook":
		body := map[string]any{"kind": message.Kind, "source": message.Source, "title": message.Title, "text": message.Text, "level": message.Level, "link": message.Link, "sentAt": time.Now().UTC().Format(time.RFC3339)}
		headers := map[string]string{}
		if secret := c.open(item.Secret); secret != "" {
			raw, _ := json.Marshal(body)
			mac := hmac.New(sha256.New, []byte(secret))
			mac.Write(raw)
			headers["X-Signature-256"] = "sha256=" + hex.EncodeToString(mac.Sum(nil))
		}
		return c.post(ctx, c.open(item.URL), body, headers, nil)
	case "slack":
		text := "*" + title + "*\n" + truncate(message.Text, 3000)
		if message.Link != "" {
			text += "\n<" + message.Link + "|Open in Server Panel>"
		}
		return c.post(ctx, c.open(item.URL), map[string]any{"text": text}, nil, nil)
	case "discord":
		content := "**" + title + "**\n" + truncate(message.Text, 1900)
		if message.Link != "" {
			content += "\n" + message.Link
		}
		return c.post(ctx, c.open(item.URL), map[string]any{"content": content}, nil, nil)
	case "teams":
		text := "**" + title + "**\n\n" + truncate(message.Text, 3000)
		if message.Link != "" {
			text += "\n\n[Open in Server Panel](" + message.Link + ")"
		}
		return c.post(ctx, c.open(item.URL), map[string]any{"@type": "MessageCard", "@context": "http://schema.org/extensions", "summary": message.Title, "title": title, "text": text}, nil, nil)
	case "pagerduty":
		endpoint := strings.TrimRight(c.open(item.URL), "/")
		if endpoint == "" {
			endpoint = "https://events.pagerduty.com/v2/enqueue"
		}
		severity := "warning"
		if critical(message.Level) {
			severity = "critical"
		} else if message.Level == "info" || message.Level == "success" {
			severity = "info"
		}
		action := "trigger"
		if message.Kind == "alert.resolved" {
			action = "resolve"
		}
		payload := map[string]any{
			"routing_key":  c.open(item.Secret),
			"event_action": action,
			"dedup_key":    truncate(message.Source+":"+message.Title, 200),
			"payload": map[string]any{
				"summary": truncate(message.Title, 1024),
				"source": func() string {
					if message.Source != "" {
						return message.Source
					}
					return "server-panel"
				}(),
				"severity": severity,
				"custom_details": map[string]any{
					"text": message.Text,
					"kind": message.Kind,
					"link": message.Link,
				},
			},
		}
		return c.post(ctx, endpoint, payload, nil, nil)
	case "telegram":
		base := strings.TrimRight(c.open(item.URL), "/")
		if base == "" {
			base = "https://api.telegram.org"
		}
		body := map[string]any{"chat_id": strings.TrimSpace(item.ChatID), "text": truncate(title+"\n"+message.Text, 4000), "disable_web_page_preview": true}
		if item.AckButton && message.EventID != "" && message.Level != "resolved" && message.Level != "success" {
			body["reply_markup"] = ackKeyboard("✅ 确认 / Acknowledge", "ack:"+message.EventID)
		}
		return c.post(ctx, base+"/bot"+c.open(item.Secret)+"/sendMessage", body, nil, func(reply map[string]any) error {
			if ok, _ := reply["ok"].(bool); !ok {
				detail, _ := reply["description"].(string)
				return fmt.Errorf("receiver rejected the message: %s", truncate(detail, 120))
			}
			return nil
		})
	case "webpush":
		return c.sendWebPush(ctx, item, title, message)
	case "bark":
		body := map[string]any{"title": title, "body": truncate(message.Text, 3000), "group": "Server Panel"}
		if message.Level == "critical" || message.Level == "error" || message.Level == "failed" {
			body["level"] = "timeSensitive"
		}
		return c.post(ctx, c.open(item.URL), body, nil, func(reply map[string]any) error {
			if code, ok := reply["code"].(float64); ok && code != 200 {
				detail, _ := reply["message"].(string)
				return fmt.Errorf("receiver rejected the message (%v): %s", code, truncate(detail, 120))
			}
			return nil
		})
	case "ntfy":
		base, topic, err := ntfyTopic(c.open(item.URL))
		if err != nil {
			return err
		}
		priority := 3
		switch message.Level {
		case "critical", "error", "failed":
			priority = 5
		case "warning":
			priority = 4
		}
		headers := map[string]string{}
		if token := c.open(item.Secret); token != "" {
			headers["Authorization"] = "Bearer " + token
		}
		return c.post(ctx, base, map[string]any{"topic": topic, "title": title, "message": truncate(message.Text, 4000), "priority": priority, "tags": []string{"server-panel"}}, headers, nil)
	case "sms", "voice":
		now := time.Now()
		if !c.phones.allow(item, message, now) {
			return ErrPhoneRepeat
		}
		if err := c.sendPhone(ctx, item, message); err != nil {
			c.phones.forget(item, message)
			return err
		}
		c.countPhone(ctx, item, now)
		return nil
	case "email":
		return c.sendMail(ctx, item, title, message)
	case "serverchan":
		return c.sendServerChan(ctx, item, title, message.Text)
	case "gotify":
		return c.sendGotify(ctx, item, title, message)
	}
	return fmt.Errorf("unknown channel type %q", item.Type)
}

// ntfyTopic splits a topic URL (https://ntfy.sh/my-topic) into the server
// to publish JSON to and the topic.
func ntfyTopic(raw string) (string, string, error) {
	parsed, err := url.Parse(strings.TrimRight(raw, "/"))
	if err != nil || parsed.Host == "" {
		return "", "", fmt.Errorf("%w: invalid ntfy URL", ErrInvalid)
	}
	index := strings.LastIndex(parsed.Path, "/")
	topic := parsed.Path[index+1:]
	if index < 0 || topic == "" {
		return "", "", fmt.Errorf("%w: the ntfy URL must end with the topic, e.g. https://ntfy.sh/my-topic", ErrInvalid)
	}
	parsed.Path, parsed.RawQuery = parsed.Path[:index], ""
	return parsed.String(), topic, nil
}

// post sends body as JSON with extra headers; check, when set, inspects the
// JSON reply.
func (c *Channels) post(ctx context.Context, target string, body any, headers map[string]string, check func(map[string]any) error) error {
	if target == "" {
		return errors.New("channel URL is not configured")
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(raw))
	if err != nil {
		return errors.New("invalid channel URL")
	}
	request.Header.Set("Content-Type", "application/json; charset=utf-8")
	request.Header.Set("User-Agent", "ServerPanel-Notify")
	for key, value := range headers {
		request.Header.Set(key, value)
	}
	response, err := c.httpClient().Do(request)
	if err != nil {
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			// The URL may carry a token (Telegram): report only the cause.
			return fmt.Errorf("could not reach the receiver: %v", urlErr.Err)
		}
		return errors.New("could not reach the receiver")
	}
	defer response.Body.Close()
	reply, _ := io.ReadAll(io.LimitReader(response.Body, 4096))
	var decoded map[string]any
	_ = json.Unmarshal(reply, &decoded)
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		if check != nil && decoded != nil {
			if err := check(decoded); err != nil {
				return err
			}
		}
		return fmt.Errorf("receiver returned HTTP %d", response.StatusCode)
	}
	if check != nil && decoded != nil {
		return check(decoded)
	}
	return nil
}

// postJSON posts body and, when codeField is set, also requires the robot's
// JSON reply to carry a zero error code.
func (c *Channels) postJSON(ctx context.Context, target string, body any, codeField string) error {
	if target == "" {
		return errors.New("channel URL is not configured")
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(raw))
	if err != nil {
		return errors.New("invalid channel URL")
	}
	request.Header.Set("Content-Type", "application/json; charset=utf-8")
	request.Header.Set("User-Agent", "ServerPanel-Notify")
	response, err := c.httpClient().Do(request)
	if err != nil {
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			return fmt.Errorf("could not reach the receiver: %v", urlErr.Err)
		}
		return err
	}
	defer response.Body.Close()
	reply, _ := io.ReadAll(io.LimitReader(response.Body, 4096))
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return fmt.Errorf("receiver returned HTTP %d", response.StatusCode)
	}
	if codeField == "" {
		return nil
	}
	var decoded map[string]any
	if json.Unmarshal(reply, &decoded) != nil {
		return nil
	}
	if code, ok := decoded[codeField].(float64); ok && code != 0 {
		detail, _ := decoded["errmsg"].(string)
		if detail == "" {
			detail, _ = decoded["msg"].(string)
		}
		return fmt.Errorf("receiver rejected the message (%v): %s", code, truncate(detail, 120))
	}
	return nil
}

func (c *Channels) sendMail(ctx context.Context, item Channel, subject string, message Message) error {
	return c.deliverMail(ctx, item, item.To, func(from string) []byte {
		return mailMessage(from, item.To, subject, message, time.Now())
	})
}

// SendMailTo sends one prepared mail through an e-mail channel to a single
// recipient, whatever the channel's own recipients and subscriptions. It is
// the system mail path (account verification, password reset, security
// notices); the channel must be an enabled e-mail channel.
func (c *Channels) SendMailTo(ctx context.Context, channelID, to, subject, plain, htmlBody string) error {
	recipient, err := mail.ParseAddress(strings.TrimSpace(to))
	if err != nil || strings.ContainsAny(recipient.Address, "\r\n") {
		return fmt.Errorf("%w: invalid recipient address", ErrInvalid)
	}
	items, err := c.load(ctx)
	if err != nil {
		return err
	}
	for _, item := range items {
		if item.ID != channelID {
			continue
		}
		if item.Type != "email" {
			return fmt.Errorf("%w: system mail needs an e-mail channel", ErrInvalid)
		}
		if !item.Enabled {
			return fmt.Errorf("%w: the system mail channel is turned off", ErrInvalid)
		}
		list := []string{recipient.Address}
		return c.deliverMail(ctx, item, list, func(from string) []byte {
			return mimeMessage(from, list, subject, plain, htmlBody, time.Now())
		})
	}
	return fmt.Errorf("%w: channel not found", ErrInvalid)
}

// deliverMail speaks SMTP to the channel's server and hands over one
// message for the given recipients; build gets the formatted sender.
func (c *Channels) deliverMail(ctx context.Context, item Channel, recipients []string, build func(from string) []byte) error {
	address := net.JoinHostPort(item.SMTPHost, strconv.Itoa(item.SMTPPort))
	deadline, ok := ctx.Deadline()
	if !ok {
		deadline = time.Now().Add(20 * time.Second)
	}
	dialer := safeDialer()
	dialer.Deadline = deadline
	var conn net.Conn
	var err error
	tlsConfig := &tls.Config{ServerName: item.SMTPHost, MinVersion: tls.VersionTLS12}
	if item.SMTPSecurity == "tls" {
		conn, err = tls.DialWithDialer(dialer, "tcp", address, tlsConfig)
	} else {
		conn, err = dialer.DialContext(ctx, "tcp", address)
	}
	if err != nil {
		return fmt.Errorf("could not reach the SMTP server: %v", err)
	}
	_ = conn.SetDeadline(deadline)
	client, err := smtp.NewClient(conn, item.SMTPHost)
	if err != nil {
		conn.Close()
		return err
	}
	defer client.Close()
	if item.SMTPSecurity == "" || item.SMTPSecurity == "starttls" {
		if ok, _ := client.Extension("STARTTLS"); !ok {
			return errors.New("the SMTP server does not offer STARTTLS; choose TLS or none")
		}
		if err := client.StartTLS(tlsConfig); err != nil {
			return err
		}
	}
	if item.SMTPUser != "" {
		if err := client.Auth(smtp.PlainAuth("", item.SMTPUser, c.open(item.SMTPPassword), item.SMTPHost)); err != nil {
			return fmt.Errorf("SMTP authentication failed: %v", err)
		}
	}
	from, err := mail.ParseAddress(item.From)
	if err != nil {
		return fmt.Errorf("%w: the channel's sender address is invalid", ErrInvalid)
	}
	if err := client.Mail(from.Address); err != nil {
		return err
	}
	for _, to := range recipients {
		parsed, err := mail.ParseAddress(to)
		if err != nil {
			return fmt.Errorf("%w: invalid recipient %q", ErrInvalid, to)
		}
		if err := client.Rcpt(parsed.Address); err != nil {
			return fmt.Errorf("recipient %s refused: %v", parsed.Address, err)
		}
	}
	writer, err := client.Data()
	if err != nil {
		return err
	}
	if _, err := writer.Write(build(from.String())); err != nil {
		return err
	}
	if err := writer.Close(); err != nil {
		return err
	}
	return client.Quit()
}
