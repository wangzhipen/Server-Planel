package notification

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

const digestKey = "notify.digest"

// DigestSettings configures the deterministic (zero-token) scheduled ops brief.
type DigestSettings struct {
	Enabled    bool     `json:"enabled"`
	Schedule   string   `json:"schedule"` // "daily" | "weekly"
	Hour       int      `json:"hour"`     // 0..23 local server time
	Weekday    int      `json:"weekday"`  // 0=Sun .. 6=Sat (used when schedule=="weekly")
	ChannelIDs []string `json:"channelIds"`
	LastSentAt string   `json:"lastSentAt,omitempty"`
	LastError  string   `json:"lastError,omitempty"`
}

type DigestHostExpiry struct {
	HostID   string `json:"hostId"`
	Name     string `json:"name"`
	DaysLeft int    `json:"daysLeft"`
	DueDate  string `json:"dueDate"`
}

type DigestCertExpiry struct {
	Domain   string `json:"domain"`
	HostID   string `json:"hostId,omitempty"`
	DaysLeft int    `json:"daysLeft"`
	NotAfter string `json:"notAfter"`
}

// DigestSnapshot is a point-in-time operational summary built without an LLM.
type DigestSnapshot struct {
	GeneratedAt    string             `json:"generatedAt"`
	ExpiringHosts  []DigestHostExpiry `json:"expiringHosts"`
	ExpiringCerts  []DigestCertExpiry `json:"expiringCerts"`
	FiringAlerts   int                `json:"firingAlerts"`
	FailedTasks24h int                `json:"failedTasks24h"`
	FailedDrills   int                `json:"failedDrills"`
	Title          string             `json:"title"`
	Markdown       string             `json:"markdown"`
}

// DigestCollector gathers current operational health facts from panel services.
type DigestCollector func(ctx context.Context) DigestSnapshot

// DigestService schedules and dispatches zero-token operational summaries.
type DigestService struct {
	Channels *Channels
	Collect  DigestCollector
	Now      func() time.Time

	mu      sync.Mutex
	lastKey string
}

func (s *DigestService) now() time.Time {
	if s != nil && s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func defaultDigestSettings() DigestSettings {
	return DigestSettings{
		Enabled:    false,
		Schedule:   "daily",
		Hour:       9,
		Weekday:    1, // Monday
		ChannelIDs: []string{},
	}
}

func normalizeDigestSettings(in DigestSettings) DigestSettings {
	if in.Schedule != "daily" && in.Schedule != "weekly" {
		in.Schedule = "daily"
	}
	if in.Hour < 0 || in.Hour > 23 {
		in.Hour = 9
	}
	if in.Weekday < 0 || in.Weekday > 6 {
		in.Weekday = 1
	}
	if in.ChannelIDs == nil {
		in.ChannelIDs = []string{}
	}
	return in
}

func (s *DigestService) Settings(ctx context.Context) (DigestSettings, error) {
	def := defaultDigestSettings()
	if s == nil || s.Channels == nil || s.Channels.Store == nil {
		return def, nil
	}
	raw, ok, err := s.Channels.Store.Get(ctx, digestKey)
	if err != nil || !ok || strings.TrimSpace(raw) == "" {
		return def, err
	}
	var out DigestSettings
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return def, nil
	}
	return normalizeDigestSettings(out), nil
}

func (s *DigestService) SaveSettings(ctx context.Context, in DigestSettings) (DigestSettings, error) {
	if s == nil || s.Channels == nil || s.Channels.Store == nil {
		return DigestSettings{}, errChannels
	}
	prev, _ := s.Settings(ctx)
	clean := normalizeDigestSettings(in)
	clean.LastSentAt = prev.LastSentAt
	clean.LastError = prev.LastError
	raw, err := json.Marshal(clean)
	if err != nil {
		return DigestSettings{}, err
	}
	if err := s.Channels.Store.SetMany(ctx, map[string]string{digestKey: string(raw)}); err != nil {
		return DigestSettings{}, err
	}
	return clean, nil
}

func (s *DigestService) recordSendStatus(ctx context.Context, sentAt time.Time, sendErr error) {
	if s == nil || s.Channels == nil || s.Channels.Store == nil {
		return
	}
	cur, err := s.Settings(ctx)
	if err != nil {
		return
	}
	if sendErr != nil {
		cur.LastError = sendErr.Error()
	} else {
		cur.LastSentAt = sentAt.UTC().Format(time.RFC3339)
		cur.LastError = ""
	}
	if raw, err := json.Marshal(cur); err == nil {
		_ = s.Channels.Store.SetMany(ctx, map[string]string{digestKey: string(raw)})
	}
}

// BuildSnapshot collects facts and renders a concise Markdown operational digest.
func (s *DigestService) BuildSnapshot(ctx context.Context) DigestSnapshot {
	now := s.now()
	var snap DigestSnapshot
	if s != nil && s.Collect != nil {
		snap = s.Collect(ctx)
	}
	if snap.GeneratedAt == "" {
		snap.GeneratedAt = now.UTC().Format(time.RFC3339)
	}
	if snap.ExpiringHosts == nil {
		snap.ExpiringHosts = []DigestHostExpiry{}
	}
	if snap.ExpiringCerts == nil {
		snap.ExpiringCerts = []DigestCertExpiry{}
	}
	snap.Title, snap.Markdown = FormatDigest(snap, now)
	return snap
}

// FormatDigest produces a deterministic, easy-to-scan Markdown brief.
func FormatDigest(snap DigestSnapshot, now time.Time) (string, string) {
	issues := len(snap.ExpiringHosts) + len(snap.ExpiringCerts) + snap.FiringAlerts + snap.FailedTasks24h + snap.FailedDrills
	dateLabel := now.Format("2006-01-02")
	title := fmt.Sprintf("运维简报 (%s)", dateLabel)
	var b strings.Builder
	if issues == 0 {
		fmt.Fprintf(&b, "**%s** — 一切正常：无告警、无失败任务、无即将到期主机或证书。", title)
		return title, b.String()
	}
	fmt.Fprintf(&b, "**%s** — 需关注概览：\n", title)
	fmt.Fprintf(&b, "- 进行中告警：%d\n", snap.FiringAlerts)
	fmt.Fprintf(&b, "- 近 24 小时失败任务：%d\n", snap.FailedTasks24h)
	fmt.Fprintf(&b, "- 失败的备份恢复演练：%d\n", snap.FailedDrills)
	if len(snap.ExpiringHosts) > 0 {
		fmt.Fprintf(&b, "\n**30 天内到期主机（%d 台）**：\n", len(snap.ExpiringHosts))
		for i, h := range snap.ExpiringHosts {
			if i >= 10 {
				fmt.Fprintf(&b, "- … 其余 %d 台请在面板查看\n", len(snap.ExpiringHosts)-10)
				break
			}
			fmt.Fprintf(&b, "- %s：剩余 %d 天（%s）\n", h.Name, h.DaysLeft, h.DueDate)
		}
	}
	if len(snap.ExpiringCerts) > 0 {
		fmt.Fprintf(&b, "\n**14 天内过期 SSL 证书（%d 个）**：\n", len(snap.ExpiringCerts))
		for i, c := range snap.ExpiringCerts {
			if i >= 10 {
				fmt.Fprintf(&b, "- … 其余 %d 个请在面板查看\n", len(snap.ExpiringCerts)-10)
				break
			}
			fmt.Fprintf(&b, "- %s：剩余 %d 天（%s）\n", c.Domain, c.DaysLeft, c.NotAfter)
		}
	}
	return title, strings.TrimSpace(b.String())
}

// SendNow builds and dispatches the digest immediately through configured channels.
func (s *DigestService) SendNow(ctx context.Context) (DigestSnapshot, error) {
	if s == nil || s.Channels == nil {
		return DigestSnapshot{}, errChannels
	}
	settings, err := s.Settings(ctx)
	if err != nil {
		return DigestSnapshot{}, err
	}
	snap := s.BuildSnapshot(ctx)
	level := "info"
	if snap.FiringAlerts > 0 || snap.FailedDrills > 0 {
		level = "warning"
	}
	channels := settings.ChannelIDs
	if len(channels) == 0 {
		// Fall back to all enabled channels when none explicitly pinned.
		if all, listErr := s.Channels.List(ctx); listErr == nil {
			for _, ch := range all {
				if ch.Enabled {
					channels = append(channels, ch.ID)
				}
			}
		}
	}
	if len(channels) == 0 {
		err = errors.New("no enabled notification channels configured")
		s.recordSendStatus(ctx, s.now(), err)
		return snap, err
	}
	s.Channels.Notify(Message{
		Kind:     EventAI,
		Title:    snap.Title,
		Text:     snap.Markdown,
		Level:    level,
		Source:   "digest",
		Link:     "/notifications",
		Channels: channels,
	})
	s.recordSendStatus(ctx, s.now(), nil)
	return snap, nil
}

// isDue reports whether a scheduled digest should fire at time now.
func isDue(settings DigestSettings, now time.Time, lastKey string) (bool, string) {
	if !settings.Enabled {
		return false, ""
	}
	if now.Hour() != settings.Hour {
		return false, ""
	}
	if settings.Schedule == "weekly" && int(now.Weekday()) != settings.Weekday {
		return false, ""
	}
	periodKey := now.Format("2006-01-02")
	if lastKey == periodKey {
		return false, ""
	}
	if settings.LastSentAt != "" {
		if t, err := time.Parse(time.RFC3339, settings.LastSentAt); err == nil && t.Local().Format("2006-01-02") == periodKey {
			return false, ""
		}
	}
	return true, periodKey
}

// Run ticks every 5 minutes until ctx is cancelled, sending the scheduled digest when due.
func (s *DigestService) Run(ctx context.Context) {
	if s == nil {
		return
	}
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			settings, err := s.Settings(ctx)
			if err != nil || !settings.Enabled {
				continue
			}
			s.mu.Lock()
			due, key := isDue(settings, s.now(), s.lastKey)
			if due {
				s.lastKey = key
			}
			s.mu.Unlock()
			if due {
				_, _ = s.SendNow(ctx)
			}
		}
	}
}
