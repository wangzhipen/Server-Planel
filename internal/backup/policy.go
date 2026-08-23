package backup

import (
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
)

type Frequency string
type Storage string

const (
	Daily  Frequency = "daily"
	Weekly Frequency = "weekly"
	Local  Storage   = "local"
	OSS    Storage   = "oss"
)

var ErrPolicyInvalid = errors.New("backup policy is invalid")

type Policy struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Kind      Kind      `json:"kind"`
	Frequency Frequency `json:"frequency"`
	Retention int       `json:"retention"`
	Storage   Storage   `json:"storage"`
	Target    string    `json:"target,omitempty"`
	Enabled   bool      `json:"enabled"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

func ValidatePolicy(item Policy) error {
	item.Name = strings.TrimSpace(item.Name)
	item.Target = strings.TrimSpace(item.Target)
	if item.Name == "" || len(item.Name) > 128 || !validKind(item.Kind) || (item.Frequency != Daily && item.Frequency != Weekly) || (item.Storage != Local && item.Storage != OSS) || item.Retention < 1 || item.Retention > 365 || item.Storage == OSS && item.Target == "" {
		return ErrPolicyInvalid
	}
	return nil
}

func NewPolicy(name string, kind Kind, frequency Frequency, retention int, storage Storage, target string, now time.Time) (Policy, error) {
	item := Policy{ID: uuid.NewString(), Name: name, Kind: kind, Frequency: frequency, Retention: retention, Storage: storage, Target: target, Enabled: true, CreatedAt: now.UTC(), UpdatedAt: now.UTC()}
	if err := ValidatePolicy(item); err != nil {
		return Policy{}, err
	}
	return item, nil
}

func (p Policy) NextRun(now time.Time) time.Time {
	stamp := now.UTC().Truncate(24 * time.Hour)
	if p.Frequency == Weekly {
		return stamp.AddDate(0, 0, 7)
	}
	return stamp.Add(24 * time.Hour)
}
