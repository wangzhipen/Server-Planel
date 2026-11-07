// Package hostprofile keeps what the operator knows about a host that the
// host cannot report itself: when its rental or licence runs out, where to
// renew it, who looks after it, and a free note. Expiry is watched and turned
// into alerts a month ahead.
package hostprofile

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

var ErrInvalid = errors.New("invalid host profile")

// DateLayout is how expiry dates are stored and exchanged: a calendar day.
const DateLayout = "2006-01-02"

type Profile struct {
	HostID    string    `json:"hostId"`
	ExpiresOn string    `json:"expiresOn,omitempty"`
	Provider  string    `json:"provider,omitempty"`
	RenewURL  string    `json:"renewUrl,omitempty"`
	Owner     string    `json:"owner,omitempty"`
	Note      string    `json:"note,omitempty"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// Empty is a profile with nothing in it: saving one removes the row.
func (p Profile) Empty() bool {
	return p.ExpiresOn == "" && p.Provider == "" && p.RenewURL == "" && p.Owner == "" && p.Note == ""
}

// Normalize trims the fields and checks them.
func Normalize(p Profile) (Profile, error) {
	p.HostID = strings.TrimSpace(p.HostID)
	p.ExpiresOn = strings.TrimSpace(p.ExpiresOn)
	p.Provider = strings.TrimSpace(p.Provider)
	p.RenewURL = strings.TrimSpace(p.RenewURL)
	p.Owner = strings.TrimSpace(p.Owner)
	p.Note = strings.TrimSpace(p.Note)
	if p.HostID == "" || len(p.HostID) > 128 {
		return p, ErrInvalid
	}
	if p.ExpiresOn != "" {
		day, err := time.Parse(DateLayout, p.ExpiresOn)
		if err != nil || day.Year() < 2000 || day.Year() > 2200 {
			return p, fmt.Errorf("%w: expiry date must be YYYY-MM-DD", ErrInvalid)
		}
	}
	if p.RenewURL != "" {
		parsed, err := url.Parse(p.RenewURL)
		if err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Host == "" || len(p.RenewURL) > 1000 {
			return p, fmt.Errorf("%w: renewal link must be an http(s) address", ErrInvalid)
		}
	}
	if utf8.RuneCountInString(p.Provider) > 80 || utf8.RuneCountInString(p.Owner) > 80 || utf8.RuneCountInString(p.Note) > 2000 {
		return p, fmt.Errorf("%w: a field is too long", ErrInvalid)
	}
	return p, nil
}

// DaysLeft counts whole days from today (in loc) to the expiry day; 0 means it
// runs out today, negative that it already has. ok is false without a date.
func DaysLeft(p Profile, now time.Time, loc *time.Location) (int, bool) {
	if p.ExpiresOn == "" {
		return 0, false
	}
	if loc == nil {
		loc = time.Local
	}
	day, err := time.ParseInLocation(DateLayout, p.ExpiresOn, loc)
	if err != nil {
		return 0, false
	}
	local := now.In(loc)
	today := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, loc)
	return int(day.Sub(today).Hours() / 24), true
}

type Store struct {
	db    *sql.DB
	once  sync.Once
	ready error
	now   func() time.Time
}

func NewStore(db *sql.DB) *Store { return &Store{db: db, now: time.Now} }

func (s *Store) ensure(ctx context.Context) error {
	s.once.Do(func() {
		_, s.ready = s.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS host_profiles (host_id TEXT PRIMARY KEY, expires_on TEXT NOT NULL DEFAULT '', provider TEXT NOT NULL DEFAULT '', renew_url TEXT NOT NULL DEFAULT '', owner TEXT NOT NULL DEFAULT '', note TEXT NOT NULL DEFAULT '', updated_at TEXT NOT NULL)`)
	})
	return s.ready
}

func (s *Store) List(ctx context.Context) ([]Profile, error) {
	if s == nil || s.db == nil {
		return []Profile{}, nil
	}
	if err := s.ensure(ctx); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT host_id,expires_on,provider,renew_url,owner,note,updated_at FROM host_profiles ORDER BY host_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []Profile{}
	for rows.Next() {
		var item Profile
		var stamp string
		if err = rows.Scan(&item.HostID, &item.ExpiresOn, &item.Provider, &item.RenewURL, &item.Owner, &item.Note, &stamp); err != nil {
			return nil, err
		}
		item.UpdatedAt, _ = time.Parse(time.RFC3339Nano, stamp)
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *Store) Get(ctx context.Context, hostID string) (Profile, error) {
	if err := s.ensure(ctx); err != nil {
		return Profile{}, err
	}
	item := Profile{HostID: hostID}
	var stamp string
	err := s.db.QueryRowContext(ctx, `SELECT expires_on,provider,renew_url,owner,note,updated_at FROM host_profiles WHERE host_id=?`, hostID).Scan(&item.ExpiresOn, &item.Provider, &item.RenewURL, &item.Owner, &item.Note, &stamp)
	if errors.Is(err, sql.ErrNoRows) {
		return item, nil
	}
	if err != nil {
		return Profile{}, err
	}
	item.UpdatedAt, _ = time.Parse(time.RFC3339Nano, stamp)
	return item, nil
}

// Save replaces a host's profile; an empty one is deleted.
func (s *Store) Save(ctx context.Context, profile Profile) (Profile, error) {
	profile, err := Normalize(profile)
	if err != nil {
		return Profile{}, err
	}
	if err = s.ensure(ctx); err != nil {
		return Profile{}, err
	}
	if profile.Empty() {
		_, err = s.db.ExecContext(ctx, `DELETE FROM host_profiles WHERE host_id=?`, profile.HostID)
		return Profile{HostID: profile.HostID}, err
	}
	profile.UpdatedAt = s.now().UTC()
	stamp := profile.UpdatedAt.Format(time.RFC3339Nano)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Profile{}, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = tx.ExecContext(ctx, `DELETE FROM host_profiles WHERE host_id=?`, profile.HostID); err != nil {
		return Profile{}, err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO host_profiles (host_id,expires_on,provider,renew_url,owner,note,updated_at) VALUES (?,?,?,?,?,?,?)`, profile.HostID, profile.ExpiresOn, profile.Provider, profile.RenewURL, profile.Owner, profile.Note, stamp); err != nil {
		return Profile{}, err
	}
	return profile, tx.Commit()
}

// Forget removes the profiles of hosts that no longer exist.
func (s *Store) Forget(ctx context.Context, keep map[string]bool) error {
	items, err := s.List(ctx)
	if err != nil {
		return err
	}
	for _, item := range items {
		if !keep[item.HostID] {
			if _, err = s.db.ExecContext(ctx, `DELETE FROM host_profiles WHERE host_id=?`, item.HostID); err != nil {
				return err
			}
		}
	}
	return nil
}

// Reminder is the alert state for one host's expiry.
type Reminder struct {
	HostID   string
	Key      string
	Level    string // warning, critical
	Days     int
	Resolved bool
}

// WarnDays is how far ahead an expiry starts to warn; CriticalDays when it turns urgent.
const (
	WarnDays     = 30
	CriticalDays = 7
)

// Reminders says, for every host with a profile, whether its expiry should be
// alerting now and how urgently. Hosts without a date resolve any old alert.
func Reminders(profiles []Profile, now time.Time, loc *time.Location) []Reminder {
	out := make([]Reminder, 0, len(profiles))
	for _, profile := range profiles {
		reminder := Reminder{HostID: profile.HostID, Key: "host-expiry:" + profile.HostID, Resolved: true}
		if days, ok := DaysLeft(profile, now, loc); ok && days <= WarnDays {
			reminder.Resolved = false
			reminder.Days = days
			reminder.Level = "warning"
			if days <= CriticalDays {
				reminder.Level = "critical"
			}
		}
		out = append(out, reminder)
	}
	return out
}
