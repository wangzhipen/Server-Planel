// Package auth owns panel identities and opaque server-side sessions.
package auth

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"sync"
	"time"
)

var (
	ErrUnauthorized = errors.New("authentication required")
	ErrUserExists   = errors.New("user already exists")
)

type User struct {
	ID, Username, Role, Password string
	Enabled                      bool
	// MustChangePassword is set when an administrator requires a new
	// password or the password is older than the policy allows; the gateway
	// then only admits the self-service password change.
	MustChangePassword bool
	// MFASetupRequired is set for administrators while the policy requires
	// two-factor authentication and they have not enabled it yet.
	MFASetupRequired bool
}
type Session struct {
	Token, UserID, SelectedHostID string
	ExpiresAt                     time.Time
}

type Store interface {
	Authenticate(context.Context, string, string) (User, error)
	User(context.Context, string) (User, error)
	UserByUsername(context.Context, string) (User, error)
	CreateSession(context.Context, Session) error
	Session(context.Context, string) (Session, error)
	DeleteSession(context.Context, string) error
	SelectHost(context.Context, string, string) error
	CreateUser(context.Context, User) error
}

// BootstrapAdmin creates the initial local administrator. It is intentionally
// idempotent so an operator can safely repeat a bootstrap command after an
// interrupted deployment without replacing an existing credential.
func (s *Service) BootstrapAdmin(ctx context.Context, username, password string) (bool, error) {
	if username == "" || password == "" {
		return false, errors.New("username and password are required")
	}
	exists, err := s.AdminExists(ctx, username)
	if err != nil {
		return false, err
	}
	if exists {
		return false, nil
	}
	if err := s.store.CreateUser(ctx, User{ID: userID(username), Username: username, Role: "admin", Password: password, Enabled: true}); errors.Is(err, ErrUserExists) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	return true, nil
}

// AdminExists lets local bootstrap callers inspect account existence without
// coupling command code to a persistence adapter.
func (s *Service) AdminExists(ctx context.Context, username string) (bool, error) {
	if _, err := s.store.UserByUsername(ctx, username); err == nil {
		return true, nil
	} else if errors.Is(err, ErrUnauthorized) {
		return false, nil
	} else {
		return false, err
	}
}
func userID(username string) string { return "local-admin:" + tokenKey(username) }

type Service struct {
	store          Store
	ttl            time.Duration
	now            func() time.Time
	policySource   PolicySource
	OnRevokeTokens func(context.Context, string)
	pendingMu      sync.Mutex
	pending        map[string]pendingMFA
	// totpSteps is the last time step each account signed in with, so a
	// code seen once (by a phishing proxy, say) cannot be used again.
	totpMu    sync.Mutex
	totpSteps map[string]uint64
	// verified is when each session (by token hash) last proved its owner:
	// at sign-in or by Reauthenticate. Sensitive actions need it recent.
	verifiedMu sync.Mutex
	verified   map[string]verification
	touchMu    sync.Mutex
	touched    map[string]time.Time
	// policyCache keeps the per-request flag computation off the settings
	// table; InvalidatePolicy drops it after a save.
	policyCache    *Policy
	policyCachedAt time.Time
	throttle       loginThrottle
	resetGuard     resetGuard
	// passkeys holds WebAuthn ceremonies between their two steps.
	passkeys passkeyCeremonies
	// directory is the LDAP directory password sign-in also asks (sso).
	directory Directory
}

func NewService(store Store, ttl time.Duration) *Service {
	return &Service{store: store, ttl: ttl, now: time.Now}
}
func (s *Service) Login(ctx context.Context, username, password string) (Session, User, error) {
	user, err := s.store.Authenticate(ctx, username, password)
	if err != nil {
		return Session{}, User{}, ErrUnauthorized
	}
	policy := Policy{SessionTimeoutMinutes: 0}
	if s.policySource != nil {
		policy = s.Policy(ctx)
	}
	session, err := s.issueSession(ctx, user, policy, "", "")
	if err != nil {
		return Session{}, User{}, err
	}
	return session, user, nil
}
func (s *Service) CurrentUser(ctx context.Context, token string) (User, error) {
	key := tokenKey(token)
	if joined, ok := s.store.(interface {
		sessionUserWithFlags(context.Context, string) (Session, User, accountFlags, error)
	}); ok {
		session, user, flags, err := joined.sessionUserWithFlags(ctx, key)
		if err != nil {
			return User{}, ErrUnauthorized
		}
		if !session.ExpiresAt.After(s.now()) {
			_ = s.store.DeleteSession(ctx, key)
			return User{}, ErrUnauthorized
		}
		if !user.Enabled {
			return User{}, ErrUnauthorized
		}
		s.touch(ctx, token)
		policy := s.cachedPolicy(ctx)
		user.MustChangePassword = flags.MustChangePassword || passwordExpired(policy, flags.PasswordChangedAt, s.now())
		user.MFASetupRequired = policy.RequireMFAForAdmins && user.Role == RoleAdmin && !flags.MFAEnabled
		return user, nil
	}
	session, err := s.store.Session(ctx, key)
	if err != nil {
		return User{}, ErrUnauthorized
	}
	if !session.ExpiresAt.After(s.now()) {
		_ = s.store.DeleteSession(ctx, key)
		return User{}, ErrUnauthorized
	}
	user, err := s.store.User(ctx, session.UserID)
	if err != nil || !user.Enabled {
		return User{}, ErrUnauthorized
	}
	s.touch(ctx, token)
	return s.authenticatedUser(ctx, user)
}

// User returns the current persisted identity for source adapters that need
// to replay a durable task without manufacturing an administrator role.
// Disabled or deleted users are rejected just like session authentication.
func (s *Service) User(ctx context.Context, id string) (User, error) {
	if s == nil || s.store == nil || id == "" {
		return User{}, ErrUnauthorized
	}
	user, err := s.store.User(ctx, id)
	if err != nil || !user.Enabled {
		return User{}, ErrUnauthorized
	}
	return s.authenticatedUser(ctx, user)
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

// PurgeExpiredSessions deletes expired sessions when the store supports it;
// expired rows already fail authentication, this only bounds table growth.
func (s *Service) PurgeExpiredSessions(ctx context.Context) (int64, error) {
	purger, ok := s.store.(interface {
		PurgeExpiredSessions(context.Context) (int64, error)
	})
	if !ok {
		return 0, nil
	}
	return purger.PurgeExpiredSessions(ctx)
}

func (s *Service) Logout(ctx context.Context, token string) error {
	if token == "" {
		return nil
	}
	key := tokenKey(token)
	s.verifiedMu.Lock()
	delete(s.verified, key)
	s.verifiedMu.Unlock()
	s.touchMu.Lock()
	delete(s.touched, key)
	s.touchMu.Unlock()
	return s.store.DeleteSession(ctx, key)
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
func (m *memoryStore) UserByUsername(_ context.Context, username string) (User, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	user, ok := m.users[m.names[username]]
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
func (m *memoryStore) CreateUser(_ context.Context, user User) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, exists := m.names[user.Username]; exists {
		return ErrUserExists
	}
	m.users[user.ID] = user
	m.names[user.Username] = user.ID
	return nil
}

// HasUsers says whether any account exists. A panel with none shows the
// first-run setup page instead of the sign-in form.
func (s *Service) HasUsers(ctx context.Context) (bool, error) {
	users, err := s.ListUsers(ctx)
	if err != nil {
		return false, err
	}
	return len(users) > 0, nil
}

// ValidUsername is the account name rule, for forms outside this package.
func ValidUsername(name string) bool { return validUsername(name) }
