// Package autopilot holds the settings that let the panel look after the
// hosts quietly: the daily brief (a health score and the few things worth a
// look today, on the dashboard and pushed once a morning), quiet hours (only
// critical alerts are sent at night; the rest wait for the brief) and the
// autonomy settings (which fixes the panel may run by itself, and where).
package autopilot

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/alerthub"
	"github.com/dapenginfo/server-panel-v4/internal/remedy"
)

var ErrInvalid = errors.New("invalid autopilot settings")

const settingsKey = "aiops.autopilot"

// BriefSettings: the daily brief is pushed at Hour (panel local time) to
// Channels (every channel subscribed to AI messages when empty).
type BriefSettings struct {
	Enabled  bool     `json:"enabled"`
	Hour     int      `json:"hour"`
	Channels []string `json:"channels"`
}

// HandoverSettings: the daily handover (design D) goes out at the brief's
// hour, separately from the brief, to the brief's channels. SendEmpty also
// sends "nothing needed you" on a quiet day.
type HandoverSettings struct {
	Enabled   bool `json:"enabled"`
	SendEmpty bool `json:"sendEmpty"`
}

// QuietSettings: between Start and End (panel local time, "HH:MM"; an End
// at or before Start ends the next day) only critical alerts are sent.
type QuietSettings struct {
	Enabled bool   `json:"enabled"`
	Start   string `json:"start"`
	End     string `json:"end"`
}

// EscalationSettings: an alert nobody acknowledges within Minutes of being
// sent goes, once, to Channels as well (critical ones; warnings too when
// Warnings is set).
type EscalationSettings struct {
	Enabled  bool     `json:"enabled"`
	Minutes  int      `json:"minutes"`
	Channels []string `json:"channels"`
	Warnings bool     `json:"warnings"`
	// More are the second and third levels: later, to other channels.
	More []EscalationLevel `json:"more"`
}

// EscalationLevel is a further escalation level, Minutes after the alert
// was first sent.
type EscalationLevel struct {
	Minutes  int      `json:"minutes"`
	Channels []string `json:"channels"`
}

type Settings struct {
	Brief      BriefSettings      `json:"brief"`
	Handover   HandoverSettings   `json:"handover"`
	Weekly     WeeklySettings     `json:"weekly"`
	Quiet      QuietSettings      `json:"quiet"`
	Escalation EscalationSettings `json:"escalation"`
	Autonomy   remedy.Autonomy    `json:"autonomy"`
	// PanelURL is the address the panel is opened at ("https://panel.example
	// .com"); messages link to it so an alert opens from a phone.
	PanelURL string `json:"panelUrl"`
	// Profile is who uses the panel: "personal" (default), "studio" or
	// "business". Only defaults depend on it (step-up suggestions, what the
	// duty card opens, which outside changes need confirming).
	Profile string `json:"profile"`
	// LastBriefAt is when the brief was last pushed.
	LastBriefAt *time.Time `json:"lastBriefAt,omitempty"`
	// LastWeeklyAt is when the weekly report was last pushed.
	LastWeeklyAt *time.Time `json:"lastWeeklyAt,omitempty"`
}

var (
	clockPattern = regexp.MustCompile(`^([01]\d|2[0-3]):[0-5]\d$`)
	urlPattern   = regexp.MustCompile(`^https?://[A-Za-z0-9.\-\[\]:]+(/[A-Za-z0-9._~\-/]*)?$`)
)

func (s Settings) normalized() Settings {
	if s.Brief.Hour < 0 || s.Brief.Hour > 23 {
		s.Brief.Hour = 8
	}
	if s.Brief.Channels == nil {
		s.Brief.Channels = []string{}
	}
	// Never configured: Monday morning.
	if !s.Weekly.Enabled && s.Weekly.Weekday == 0 && s.Weekly.Hour == 0 && s.Weekly.Channels == nil {
		s.Weekly.Weekday, s.Weekly.Hour = 1, 9
	}
	if s.Weekly.Weekday < 0 || s.Weekly.Weekday > 6 {
		s.Weekly.Weekday = 1
	}
	if s.Weekly.Hour < 0 || s.Weekly.Hour > 23 {
		s.Weekly.Hour = 9
	}
	if s.Weekly.Channels == nil {
		s.Weekly.Channels = []string{}
	}
	if s.Escalation.Minutes < 5 || s.Escalation.Minutes > 1440 {
		s.Escalation.Minutes = 15
	}
	if s.Escalation.Channels == nil {
		s.Escalation.Channels = []string{}
	}
	// Further levels come later than the one before, up to three in all;
	// a level with no channel is dropped.
	more := []EscalationLevel{}
	previous := s.Escalation.Minutes
	for _, level := range s.Escalation.More {
		if len(more) == 2 || level.Minutes <= previous || level.Minutes > 2880 || len(level.Channels) == 0 {
			continue
		}
		more = append(more, level)
		previous = level.Minutes
	}
	s.Escalation.More = more
	if !clockPattern.MatchString(s.Quiet.Start) {
		s.Quiet.Start = "23:00"
	}
	if !clockPattern.MatchString(s.Quiet.End) {
		s.Quiet.End = "08:00"
	}
	actions := map[string]string{}
	for _, category := range remedy.Categories {
		actions[category] = remedy.ModeSuggest
		if mode := s.Autonomy.Actions[category]; mode == remedy.ModeAuto || mode == remedy.ModeDryRun {
			actions[category] = mode
		}
	}
	s.Autonomy.Actions = actions
	if s.Autonomy.MaxPerHour < 1 || s.Autonomy.MaxPerHour > 10 {
		s.Autonomy.MaxPerHour = remedy.DefaultMaxPerHour
	}
	if s.Autonomy.Hosts == nil {
		s.Autonomy.Hosts = []string{}
	}
	sort.Strings(s.Autonomy.Hosts)
	if s.Profile != remedy.ProfileStudio && s.Profile != remedy.ProfileBusiness {
		s.Profile = remedy.ProfilePersonal
	}
	s.Autonomy.Profile = s.Profile
	s.Autonomy.Ladder = s.Autonomy.Ladder.WithDefaults(s.Profile)
	categoryHosts := map[string][]string{}
	for _, category := range remedy.Categories {
		if hosts, ok := s.Autonomy.CategoryHosts[category]; ok {
			hosts = append([]string{}, hosts...)
			sort.Strings(hosts)
			categoryHosts[category] = hosts
		}
	}
	s.Autonomy.CategoryHosts = categoryHosts
	return s
}

// SetCategory changes one category's mode, and with hosts the hosts it
// runs on by itself (trust ladder); everything else is kept.
func (s *Service) SetCategory(ctx context.Context, category, mode string, hosts []string) error {
	value := s.Settings(ctx)
	// The cached settings share their maps; change copies.
	actions := map[string]string{}
	for key, item := range value.Autonomy.Actions {
		actions[key] = item
	}
	actions[category] = mode
	categoryHosts := map[string][]string{}
	for key, item := range value.Autonomy.CategoryHosts {
		categoryHosts[key] = item
	}
	if hosts != nil {
		categoryHosts[category] = hosts
	}
	value.Autonomy.Actions, value.Autonomy.CategoryHosts = actions, categoryHosts
	_, err := s.Save(ctx, value)
	return err
}

// Store keeps the settings (the panel settings table).
type Store interface {
	GetJSON(ctx context.Context, key string, target any) (bool, error)
	SetJSON(ctx context.Context, key string, value any) error
}

type Service struct {
	Store    Store
	Location *time.Location
	// Brief sources; each is optional.
	Sources Sources
	// Notify pushes the brief; it returns how many deliveries started.
	Notify func(level, title, text string, channels []string) int
	Now    func() time.Time

	mu       sync.Mutex
	cached   *Settings
	cachedAt time.Time
	scoredAt time.Time // when the health score was last recorded
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Service) location() *time.Location {
	if s.Location != nil {
		return s.Location
	}
	return time.Local
}

// Settings reads the settings (cached for 30 seconds: quiet hours and
// autonomy are asked for each alert).
func (s *Service) Settings(ctx context.Context) Settings {
	s.mu.Lock()
	if s.cached != nil && s.now().Sub(s.cachedAt) < 30*time.Second {
		value := *s.cached
		s.mu.Unlock()
		return value
	}
	s.mu.Unlock()
	var value Settings
	if s.Store != nil {
		_, _ = s.Store.GetJSON(ctx, settingsKey, &value)
	}
	value = value.normalized()
	s.mu.Lock()
	s.cached, s.cachedAt = &value, s.now()
	s.mu.Unlock()
	return value
}

// Save stores new settings; the brief's last push time is kept.
func (s *Service) Save(ctx context.Context, value Settings) (Settings, error) {
	if s.Store == nil {
		return Settings{}, errors.New("settings are unavailable")
	}
	if value.Quiet.Start != "" && !clockPattern.MatchString(value.Quiet.Start) || value.Quiet.End != "" && !clockPattern.MatchString(value.Quiet.End) {
		return Settings{}, fmt.Errorf("%w: quiet hours are HH:MM", ErrInvalid)
	}
	if value.Brief.Hour < 0 || value.Brief.Hour > 23 || value.Weekly.Hour < 0 || value.Weekly.Hour > 23 {
		return Settings{}, fmt.Errorf("%w: the brief hour is 0-23", ErrInvalid)
	}
	if value.Weekly.Weekday < 0 || value.Weekly.Weekday > 6 {
		return Settings{}, fmt.Errorf("%w: the weekly report day is 0-6", ErrInvalid)
	}
	value.PanelURL = strings.TrimRight(strings.TrimSpace(value.PanelURL), "/")
	if value.PanelURL != "" && (len(value.PanelURL) > 200 || !urlPattern.MatchString(value.PanelURL)) {
		return Settings{}, fmt.Errorf("%w: the panel address is http(s)://host[:port]", ErrInvalid)
	}
	if len(value.Autonomy.Hosts) > 500 || len(value.Brief.Channels) > 50 || len(value.Weekly.Channels) > 50 {
		return Settings{}, fmt.Errorf("%w: too many hosts or channels", ErrInvalid)
	}
	current := s.Settings(ctx)
	value.LastBriefAt, value.LastWeeklyAt = current.LastBriefAt, current.LastWeeklyAt
	if value.Weekly.Channels == nil {
		value.Weekly.Channels = []string{}
	}
	value = value.normalized()
	if err := s.Store.SetJSON(ctx, settingsKey, value); err != nil {
		return Settings{}, err
	}
	s.mu.Lock()
	s.cached, s.cachedAt = &value, s.now()
	s.mu.Unlock()
	return value, nil
}

// Autonomy is the autonomy part of the settings (for the remedy service).
func (s *Service) Autonomy(ctx context.Context) remedy.Autonomy {
	return s.Settings(ctx).Autonomy
}

// Link is where an alert opens in the panel, if its address is known.
func (s *Service) Link(eventID string) string {
	base := s.Settings(context.Background()).PanelURL
	if base == "" || eventID == "" {
		return ""
	}
	return base + "/alerts?event=" + url.QueryEscape(eventID)
}

// PanelLink is the full address of a panel path ("/ai?waiting=…") for a
// message read on a phone; empty until the panel address is set.
func (s *Service) PanelLink(path string) string {
	base := s.Settings(context.Background()).PanelURL
	if base == "" || path == "" {
		return ""
	}
	return base + path
}

// Escalation is the rule for unacknowledged alerts; none when it is off.
func (s *Service) Escalation(ctx context.Context) alerthub.Escalation {
	value := s.Settings(ctx).Escalation
	if !value.Enabled || len(value.Channels) == 0 {
		return alerthub.Escalation{}
	}
	steps := []alerthub.EscalationStep{{After: time.Duration(value.Minutes) * time.Minute, Channels: value.Channels}}
	for _, level := range value.More {
		steps = append(steps, alerthub.EscalationStep{After: time.Duration(level.Minutes) * time.Minute, Channels: level.Channels})
	}
	return alerthub.Escalation{Steps: steps, Warnings: value.Warnings}
}

// Quiet reports whether an alert of this level waits for the brief now.
func (s *Service) Quiet(level string, at time.Time) bool {
	if level == "critical" {
		return false
	}
	quiet := s.Settings(context.Background()).Quiet
	return quiet.Enabled && inWindow(quiet.Start, quiet.End, at.In(s.location()))
}

// inWindow reports whether the local clock time of at falls between start
// and end ("HH:MM"; an end at or before the start ends the next day).
func inWindow(start, end string, at time.Time) bool {
	minutes := func(value string) int {
		var hour, minute int
		_, _ = fmt.Sscanf(value, "%d:%d", &hour, &minute)
		return hour*60 + minute
	}
	from, to, now := minutes(start), minutes(end), at.Hour()*60+at.Minute()
	if from < to {
		return now >= from && now < to
	}
	return now >= from || now < to
}
