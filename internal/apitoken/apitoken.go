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
	"regexp"
	"sort"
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
	ID       string `json:"id"`
	Name     string `json:"name"`
	UserID   string `json:"userId"`
	Username string `json:"username"`
	ReadOnly bool   `json:"readOnly"`
	// Hosts and Modules narrow what the token reaches; empty means every
	// host or module its owner can reach. See Allows.
	Hosts      []string   `json:"hosts,omitempty"`
	Modules    []string   `json:"modules,omitempty"`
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

// Scope narrows a new token to some hosts and modules.
type Scope struct {
	Hosts   []string
	Modules []string
}

// Create issues a token for the user; the secret is returned once.
func (s *Service) Create(ctx context.Context, userID, username, name string, readOnly bool, days int, scopes ...Scope) (Token, string, error) {
	name = strings.TrimSpace(name)
	if userID == "" || name == "" || len([]rune(name)) > 64 || days < 0 || days > 3650 {
		return Token{}, "", ErrInvalid
	}
	var scope Scope
	if len(scopes) > 0 {
		scope = scopes[0]
	}
	hosts, err := cleanList(scope.Hosts, hostIDShape, 100)
	if err != nil {
		return Token{}, "", fmt.Errorf("%w: hosts", ErrInvalid)
	}
	modules, err := cleanList(scope.Modules, moduleShape, 40)
	if err != nil {
		return Token{}, "", fmt.Errorf("%w: modules", ErrInvalid)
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
	token := Token{ID: "tok-" + hex.EncodeToString(id), Name: name, UserID: userID, Username: username, ReadOnly: readOnly, Hosts: hosts, Modules: modules, Hint: secret[:len(Prefix)+6], Hash: digest(secret), CreatedAt: now}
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

var (
	hostIDShape = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,128}$`)
	moduleShape = regexp.MustCompile(`^[a-z0-9-]{1,40}$`)
)

func cleanList(values []string, shape *regexp.Regexp, limit int) ([]string, error) {
	seen := map[string]bool{}
	out := []string{}
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" || seen[value] {
			continue
		}
		if !shape.MatchString(value) {
			return nil, ErrInvalid
		}
		seen[value] = true
		out = append(out, value)
	}
	if len(out) > limit {
		return nil, ErrInvalid
	}
	sort.Strings(out)
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

// Allows says whether the token may call path (an /api/v8 path), and why
// not. Allows is checked on every request, read-only tokens too. A host-limited token reaches its hosts' own pages
// (/api/v8/hosts/{id}/…) and the host list, and nothing that is not about
// one host: a route that names its host in the body could not be checked.
// A module-limited token reaches only the modules named: for a host page the
// part after the host (docker, files, operations/cron counts as cron), for
// anything else the first part after /api/v8/.
func (t Token) Allows(path string) error {
	if len(t.Hosts) == 0 && len(t.Modules) == 0 {
		return nil
	}
	rest, ok := strings.CutPrefix(path, "/api/v8/")
	if !ok {
		return errors.New("this API token only reaches /api/v8")
	}
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	for _, part := range parts {
		if part == "" || part == "." || part == ".." {
			return errors.New("this API token cannot call an unclean path")
		}
	}
	module := parts[0]
	hostID := ""
	if parts[0] == "hosts" && len(parts) >= 2 {
		hostID = parts[1]
		module = "host"
		if len(parts) >= 3 {
			module = parts[2]
			if module == "operations" && len(parts) >= 4 {
				module = parts[3]
			}
		}
	}
	if len(t.Hosts) > 0 {
		switch {
		case parts[0] == "hosts" && len(parts) == 1:
			// the host list
		case hostID == "":
			return errors.New("this API token is limited to some hosts and cannot call " + path)
		case !contains(t.Hosts, hostID):
			return errors.New("this API token is not allowed on this host")
		}
	}
	if len(t.Modules) > 0 && !(parts[0] == "hosts" && len(parts) <= 2) && !coversModule(t.Modules, module) {
		return errors.New("this API token is not allowed to use " + module)
	}
	return nil
}

func contains(list []string, value string) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}
	return false
}

// coversModule: "database" also covers database-pitr and
// database-replication, the pages that belong to it.
func coversModule(modules []string, module string) bool {
	for _, item := range modules {
		if item == module || strings.HasPrefix(module, item+"-") {
			return true
		}
	}
	return false
}
