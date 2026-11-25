// Package apitoken issues personal API tokens: a script or tool sends
// "Authorization: Bearer spk_…" and acts as the user who created the token,
// optionally limited to reading. Only a SHA-256 of each token is stored.
package apitoken

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

const (
	Prefix      = "spk_"
	settingsKey = "api.tokens"
	maxPerUser  = 20
	maxTotal    = 200
)

var (
	ErrInvalid  = errors.New("invalid API token request")
	ErrNotFound = errors.New("API token not found")
	ErrDenied   = errors.New("API token is invalid or expired")
)

// Token is one issued token; Hash never leaves the server.
type Token struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	UserID     string     `json:"userId"`
	Username   string     `json:"username"`
	ReadOnly   bool       `json:"readOnly"`
	Hint       string     `json:"hint"` // first characters, to recognise it
	Hash       string     `json:"hash,omitempty"`
	CreatedAt  time.Time  `json:"createdAt"`
	ExpiresAt  *time.Time `json:"expiresAt,omitempty"`
	LastUsedAt *time.Time `json:"lastUsedAt,omitempty"`
}

// Store is the settings key-value store.
type Store interface {
	Get(context.Context, string) (string, bool, error)
	SetMany(context.Context, map[string]string) error
}

type Service struct {
	Store Store
	Now   func() time.Time
	mu    sync.Mutex
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Service) load(ctx context.Context) ([]Token, error) {
	if s == nil || s.Store == nil {
		return nil, errors.New("API tokens are unavailable")
	}
	raw, ok, err := s.Store.Get(ctx, settingsKey)
	if err != nil || !ok || raw == "" {
		return []Token{}, err
	}
	items := []Token{}
	if err := json.Unmarshal([]byte(raw), &items); err != nil {
		return nil, err
	}
	return items, nil
}

func (s *Service) save(ctx context.Context, items []Token) error {
	raw, err := json.Marshal(items)
	if err != nil {
		return err
	}
	return s.Store.SetMany(ctx, map[string]string{settingsKey: string(raw)})
}

func digest(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

func public(item Token) Token {
	item.Hash = ""
	return item
}

// Create issues a token for the user; the secret is returned once.
func (s *Service) Create(ctx context.Context, userID, username, name string, readOnly bool, days int) (Token, string, error) {
	name = strings.TrimSpace(name)
	if userID == "" || name == "" || len([]rune(name)) > 64 || days < 0 || days > 3650 {
		return Token{}, "", ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	items, err := s.load(ctx)
	if err != nil {
		return Token{}, "", err
	}
	mine := 0
	for _, item := range items {
		if item.UserID == userID {
			mine++
		}
	}
	if mine >= maxPerUser || len(items) >= maxTotal {
		return Token{}, "", fmt.Errorf("%w: at most %d tokens per user", ErrInvalid, maxPerUser)
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return Token{}, "", err
	}
	secret := Prefix + base64.RawURLEncoding.EncodeToString(raw)
	id := make([]byte, 6)
	_, _ = rand.Read(id)
	now := s.now().UTC()
	token := Token{ID: "tok-" + hex.EncodeToString(id), Name: name, UserID: userID, Username: username, ReadOnly: readOnly, Hint: secret[:len(Prefix)+6], Hash: digest(secret), CreatedAt: now}
	if days > 0 {
		expires := now.Add(time.Duration(days) * 24 * time.Hour)
		token.ExpiresAt = &expires
	}
	if err := s.save(ctx, append(items, token)); err != nil {
		return Token{}, "", err
	}
	return public(token), secret, nil
}

// List returns a user's tokens, or everyone's for all.
func (s *Service) List(ctx context.Context, userID string, all bool) ([]Token, error) {
	items, err := s.load(ctx)
	if err != nil {
		return nil, err
	}
	out := []Token{}
	for _, item := range items {
		if all || item.UserID == userID {
			out = append(out, public(item))
		}
	}
	return out, nil
}

// Delete revokes a token: its owner's, or any for an administrator.
func (s *Service) Delete(ctx context.Context, id, userID string, admin bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	items, err := s.load(ctx)
	if err != nil {
		return err
	}
	for index, item := range items {
		if item.ID == id && (admin || item.UserID == userID) {
			return s.save(ctx, append(items[:index:index], items[index+1:]...))
		}
	}
	return ErrNotFound
}

// RevokeByUser removes all API tokens belonging to a user (e.g. on disable,
// deletion, or password reset) so compromised tokens cannot survive.
func (s *Service) RevokeByUser(ctx context.Context, userID string) (int, error) {
	if s == nil || strings.TrimSpace(userID) == "" {
		return 0, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	items, err := s.load(ctx)
	if err != nil {
		return 0, err
	}
	kept := make([]Token, 0, len(items))
	removed := 0
	for _, item := range items {
		if item.UserID == userID {
			removed++
			continue
		}
		kept = append(kept, item)
	}
	if removed == 0 {
		return 0, nil
	}
	if err := s.save(ctx, kept); err != nil {
		return 0, err
	}
	return removed, nil
}

// Verify finds the token a bearer secret belongs to and records its use
// (at most once a minute).
func (s *Service) Verify(ctx context.Context, secret string) (Token, error) {
	if !strings.HasPrefix(secret, Prefix) || len(secret) > 128 {
		return Token{}, ErrDenied
	}
	want := digest(secret)
	s.mu.Lock()
	defer s.mu.Unlock()
	items, err := s.load(ctx)
	if err != nil {
		return Token{}, err
	}
	now := s.now().UTC()
	for index, item := range items {
		if subtle.ConstantTimeCompare([]byte(item.Hash), []byte(want)) != 1 {
			continue
		}
		if item.ExpiresAt != nil && now.After(*item.ExpiresAt) {
			return Token{}, ErrDenied
		}
		if item.LastUsedAt == nil || now.Sub(*item.LastUsedAt) > time.Minute {
			items[index].LastUsedAt = &now
			_ = s.save(ctx, items)
		}
		return public(items[index]), nil
	}
	return Token{}, ErrDenied
}
