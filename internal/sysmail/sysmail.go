// Package sysmail sends the panel's own mail to a single person: account
// verification links, password resets and security notices (account plan
// A1). It goes out through one of the e-mail notification channels, chosen
// under Settings → Mail, in the recipient's interface language. Mail holds
// links and the necessary explanation only, never a password, and each
// address gets a few messages per hour at most, so the panel cannot be used
// to flood someone's inbox.
package sysmail

import (
	"context"
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"sync"
	"time"
)

const settingsKey = "system.mail"

// Settings is the saved choice: the e-mail channel system mail goes out
// through (empty: system mail is off).
type Settings struct {
	ChannelID string `json:"channelId"`
}

// SettingsStore keeps the choice (settings.Service).
type SettingsStore interface {
	GetJSON(ctx context.Context, key string, target any) (bool, error)
	SetJSON(ctx context.Context, key string, value any) error
}

// Sender delivers one prepared mail (notification.Channels).
type Sender interface {
	SendMailTo(ctx context.Context, channelID, to, subject, plain, htmlBody string) error
}

// Outcome is one attempt, for the audit log: the template, a masked
// recipient and the error (nil when sent).
type Outcome struct {
	Template string
	To       string
	Err      error
}

var (
	// ErrNotConfigured: no channel chosen for system mail.
	ErrNotConfigured = errors.New("系统邮件还没有设置发件渠道")
	// ErrRateLimited: too many messages to this address lately.
	ErrRateLimited = errors.New("发给这个邮箱的邮件太多，请稍后再试")
	// ErrInvalid: a bad address or unknown template.
	ErrInvalid = errors.New("invalid system mail")
)

// Limits per recipient address.
const (
	burstWindow = 10 * time.Minute
	burstMax    = 5
	dayWindow   = 24 * time.Hour
	dayMax      = 20
)

// Mailer renders and sends system mail.
type Mailer struct {
	Settings SettingsStore
	Sender   Sender
	// Record hears every attempt (sent, failed or refused).
	Record func(ctx context.Context, outcome Outcome)

	now  func() time.Time
	mu   sync.Mutex
	sent map[string][]time.Time
}

// New returns a mailer over the settings store and the channel sender.
func New(settings SettingsStore, sender Sender) *Mailer {
	return &Mailer{Settings: settings, Sender: sender, now: time.Now, sent: map[string][]time.Time{}}
}

func (m *Mailer) clock() time.Time {
	if m.now == nil {
		return time.Now()
	}
	return m.now()
}

// Load returns the saved settings (zero value when never saved).
func (m *Mailer) Load(ctx context.Context) (Settings, error) {
	var value Settings
	if m == nil || m.Settings == nil {
		return value, ErrNotConfigured
	}
	_, err := m.Settings.GetJSON(ctx, settingsKey, &value)
	return value, err
}

// Save stores the channel choice; the caller checks that the channel is an
// e-mail channel (it lives in another package).
func (m *Mailer) Save(ctx context.Context, value Settings) (Settings, error) {
	if m == nil || m.Settings == nil {
		return Settings{}, ErrNotConfigured
	}
	value.ChannelID = strings.TrimSpace(value.ChannelID)
	if len(value.ChannelID) > 64 || strings.ContainsAny(value.ChannelID, "\x00\r\n") {
		return Settings{}, fmt.Errorf("%w: channel id", ErrInvalid)
	}
	return value, m.Settings.SetJSON(ctx, settingsKey, value)
}

// Configured reports whether system mail has a channel.
func (m *Mailer) Configured(ctx context.Context) bool {
	value, err := m.Load(ctx)
	return err == nil && value.ChannelID != ""
}

// Mail is one message to send.
type Mail struct {
	To       string
	Language string
	Template string
	Data     Data
}

// Send renders the template in the recipient's language and sends it,
// within the per-address limits.
func (m *Mailer) Send(ctx context.Context, item Mail) (err error) {
	if m == nil {
		return ErrNotConfigured
	}
	masked := Mask(item.To)
	defer func() {
		if m != nil && m.Record != nil {
			m.Record(ctx, Outcome{Template: item.Template, To: masked, Err: err})
		}
	}()
	address, parseErr := mail.ParseAddress(strings.TrimSpace(item.To))
	if parseErr != nil || address.Address == "" {
		return fmt.Errorf("%w: recipient address", ErrInvalid)
	}
	subject, plain, htmlBody, renderErr := Render(item.Template, item.Language, item.Data, m.clock())
	if renderErr != nil {
		return renderErr
	}
	settings, loadErr := m.Load(ctx)
	if loadErr != nil {
		return loadErr
	}
	if settings.ChannelID == "" || m.Sender == nil {
		return ErrNotConfigured
	}
	if !m.allow(address.Address) {
		return ErrRateLimited
	}
	return m.Sender.SendMailTo(ctx, settings.ChannelID, address.Address, subject, plain, htmlBody)
}

// allow counts an attempt to an address against both windows.
func (m *Mailer) allow(address string) bool {
	key := strings.ToLower(address)
	now := m.clock()
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.sent == nil {
		m.sent = map[string][]time.Time{}
	}
	kept := m.sent[key][:0]
	burst := 0
	for _, at := range m.sent[key] {
		if now.Sub(at) < dayWindow {
			kept = append(kept, at)
			if now.Sub(at) < burstWindow {
				burst++
			}
		}
	}
	if burst >= burstMax || len(kept) >= dayMax {
		m.sent[key] = kept
		return false
	}
	m.sent[key] = append(kept, now)
	// Forget addresses nobody wrote to for a day, so the map stays small.
	if len(m.sent) > 1024 {
		for other, times := range m.sent {
			if len(times) == 0 || now.Sub(times[len(times)-1]) >= dayWindow {
				delete(m.sent, other)
			}
		}
	}
	return true
}

// Mask hides most of the local part: "alice@example.com" → "a***@example.com".
func Mask(address string) string {
	address = strings.TrimSpace(address)
	at := strings.LastIndex(address, "@")
	if at <= 0 {
		if address == "" {
			return ""
		}
		return "***"
	}
	local := []rune(address[:at])
	return string(local[:1]) + "***" + address[at:]
}
