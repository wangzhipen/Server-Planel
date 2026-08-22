// Package license defines the V4.1 commercial boundary without payment or
// billing integration. Validation is explicit and can be enabled by policy.
package license

import (
	"errors"
	"strings"
	"time"
)

type License struct {
	ID        string    `json:"id"`
	Version   string    `json:"version"`
	Edition   string    `json:"edition"`
	Features  []string  `json:"features,omitempty"`
	ExpiresAt time.Time `json:"expiresAt"`
	MaxAgents int       `json:"maxAgents"`
	MaxUsers  int       `json:"maxUsers"`
	IssuedAt  time.Time `json:"issuedAt"`
}

var (
	ErrInvalid = errors.New("license is invalid")
	ErrExpired = errors.New("license has expired")
	ErrLimit   = errors.New("license limit exceeded")
)

func (item License) Validate(now time.Time, agents, users int) error {
	if item.Version == "" || (item.Edition != "community" && item.Edition != "professional") || item.ExpiresAt.IsZero() || item.MaxAgents < 1 || item.MaxUsers < 1 {
		return ErrInvalid
	}
	if !now.Before(item.ExpiresAt) {
		return ErrExpired
	}
	if agents > item.MaxAgents || users > item.MaxUsers {
		return ErrLimit
	}
	return nil
}

func (item License) Allows(feature string) bool {
	feature = strings.ToLower(strings.TrimSpace(feature))
	if feature == "" {
		return false
	}
	if item.Edition == "professional" {
		return true
	}
	for _, allowed := range item.Features {
		if strings.EqualFold(strings.TrimSpace(allowed), feature) {
			return true
		}
	}
	return feature == "dashboard" || feature == "monitoring" || feature == "terminal" || feature == "files"
}
