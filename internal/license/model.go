// Package license defines the V4.1 commercial boundary without payment or
// billing integration. Validation is explicit and can be enabled by policy.
package license

import (
	"errors"
	"time"
)

type License struct {
	ID        string    `json:"id"`
	Version   string    `json:"version"`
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
	if item.Version == "" || item.ExpiresAt.IsZero() || item.MaxAgents < 1 || item.MaxUsers < 1 {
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
