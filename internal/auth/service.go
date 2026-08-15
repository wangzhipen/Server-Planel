// Package auth owns panel identities and opaque server-side sessions.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"sync"
	"time"
)

var ErrUnauthorized = errors.New("authentication required")

type User struct {
	ID, Username, Role, Password string
	Enabled                      bool
}
type Session struct {
	Token, UserID, SelectedHostID string
	ExpiresAt                     time.Time
}

type Store interface {
	Authenticate(context.Context, string, string) (User, error)
	User(context.Context, string) (User, error)
	CreateSession(context.Context, Session) error
	Session(context.Context, string) (Session, error)
	DeleteSession(context.Context, string) error
	SelectHost(context.Context, string, string) error
}

type Service struct {
	store Store
	ttl   time.Duration
	now   func() time.Time
}

func NewService(store Store, ttl time.Duration) *Service {
	return &Service{store: store, ttl: ttl, now: time.Now}
}
func (s *Service) Login(ctx context.Context, username, password string) (Session, User, error) {
	user, err := s.store.Authenticate(ctx, username, password)
	if err != nil {
		return Session{}, User{}, ErrUnauthorized
	}
	bytes := make([]byte, 32)
	if _, err = rand.Read(bytes); err != nil {
		return Session{}, User{}, err
	}
	session := Session{Token: base64.RawURLEncoding.EncodeToString(bytes), UserID: user.ID, ExpiresAt: s.now().Add(s.ttl)}
	persisted := session
	persisted.Token = tokenKey(session.Token)
	if err = s.store.CreateSession(ctx, persisted); err != nil {
		return Session{}, User{}, err
	}
	return session, user, nil
}
func (s *Service) CurrentUser(ctx context.Context, token string) (User, error) {
	session, err := s.store.Session(ctx, tokenKey(token))
	if err != nil {
		return User{}, ErrUnauthorized
	}
	if !session.ExpiresAt.After(s.now()) {
		_ = s.store.DeleteSession(ctx, tokenKey(token))
		return User{}, ErrUnauthorized
	}
	user, err := s.store.User(ctx, session.UserID)
	if err != nil || !user.Enabled {
		return User{}, ErrUnauthorized
	}
	return user, nil
}
func (s *Service) Session(ctx context.Context, token string) (Session, error) {
	session, err := s.store.Session(ctx, tokenKey(token))
	if err != nil {
		return Session{}, ErrUnauthorized
	}
	if !session.ExpiresAt.After(s.now()) {
		_ = s.store.DeleteSession(ctx, tokenKey(token))
		return Session{}, ErrUnauthorized
	}
	return session, nil
}
func (s *Service) SetSelectedHost(ctx context.Context, token, hostID string) error {
	if _, err := s.CurrentUser(ctx, token); err != nil {
		return err
	}
	return s.store.SelectHost(ctx, tokenKey(token), hostID)
}
func (s *Service) Logout(ctx context.Context, token string) error {
	if token == "" {
		return nil
	}
	return s.store.DeleteSession(ctx, tokenKey(token))
}
func tokenKey(token string) string {
	digest := sha256.Sum256([]byte(token))
	return base64.RawURLEncoding.EncodeToString(digest[:])
}

type memoryStore struct {
	mu       sync.Mutex
	users    map[string]User
	names    map[string]string
	sessions map[string]Session
}

func NewMemoryStore() *memoryStore {
	return &memoryStore{users: map[string]User{}, names: map[string]string{}, sessions: map[string]Session{}}
}
func (m *memoryStore) AddUser(user User) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.users[user.ID] = user
	m.names[user.Username] = user.ID
}
func (m *memoryStore) Authenticate(_ context.Context, username, password string) (User, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	user, ok := m.users[m.names[username]]
	if !ok || !user.Enabled || user.Password != password {
		return User{}, ErrUnauthorized
	}
	return user, nil
}
func (m *memoryStore) User(_ context.Context, id string) (User, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	user, ok := m.users[id]
	if !ok {
		return User{}, ErrUnauthorized
	}
	return user, nil
}
func (m *memoryStore) CreateSession(_ context.Context, session Session) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sessions[session.Token] = session
	return nil
}
func (m *memoryStore) Session(_ context.Context, token string) (Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	session, ok := m.sessions[token]
	if !ok {
		return Session{}, ErrUnauthorized
	}
	return session, nil
}
func (m *memoryStore) DeleteSession(_ context.Context, token string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.sessions, token)
	return nil
}
func (m *memoryStore) SelectHost(_ context.Context, token, hostID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	session, ok := m.sessions[token]
	if !ok {
		return ErrUnauthorized
	}
	session.SelectedHostID = hostID
	m.sessions[token] = session
	return nil
}
