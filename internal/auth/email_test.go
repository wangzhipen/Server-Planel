package auth

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

// memoryEmails mirrors the PostgreSQL statements of email_postgres.go.
type memoryEmails struct {
	*identityPolicyStore
	mu     sync.Mutex
	users  map[string]*emailRow
	failed error
}

type emailRow struct {
	username, email, pending, tokenHash, language string
	verified, expires                             time.Time
}

func newMemoryEmails() *memoryEmails {
	m := NewMemoryStore()
	m.AddUser(User{ID: "u1", Username: "alice", Role: RoleMember, Password: "fixture", Enabled: true})
	m.AddUser(User{ID: "u2", Username: "bob", Role: RoleMember, Password: "fixture", Enabled: true})
	return &memoryEmails{identityPolicyStore: &identityPolicyStore{Store: m}, users: map[string]*emailRow{"u1": {username: "alice", email: "old@example.com", verified: time.Unix(1, 0)}, "u2": {username: "bob"}}}
}

func (m *memoryEmails) emailState(_ context.Context, id string) (EmailState, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	row, ok := m.users[id]
	if !ok {
		return EmailState{}, ErrUserNotFound
	}
	return EmailState{Email: row.email, VerifiedAt: row.verified, Pending: row.pending, PendingExpires: row.expires, Language: row.language}, nil
}

func (m *memoryEmails) takenLocked(email, except string) bool {
	for id, row := range m.users {
		if id != except && strings.EqualFold(row.email, email) && !row.verified.IsZero() {
			return true
		}
	}
	return false
}

func (m *memoryEmails) emailTaken(_ context.Context, email, except string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.takenLocked(email, except), m.failed
}

func (m *memoryEmails) setPendingEmail(_ context.Context, id, email, hash string, expires time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	row := m.users[id]
	row.pending, row.tokenHash, row.expires = email, hash, expires
	return nil
}

func (m *memoryEmails) clearPendingEmail(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	row := m.users[id]
	row.pending, row.tokenHash, row.expires = "", "", time.Time{}
	return nil
}

func (m *memoryEmails) confirmEmail(_ context.Context, hash string, now time.Time) (EmailChange, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, row := range m.users {
		if hash == "" || row.tokenHash != hash || !row.expires.After(now) || row.pending == "" || m.takenLocked(row.pending, id) {
			continue
		}
		change := EmailChange{UserID: id, Username: row.username, OldEmail: row.email, OldVerified: !row.verified.IsZero(), NewEmail: row.pending, Language: row.language}
		row.email, row.verified, row.pending, row.tokenHash, row.expires = row.pending, now, "", "", time.Time{}
		return change, nil
	}
	return EmailChange{}, ErrEmailToken
}

func (m *memoryEmails) setMailLanguage(_ context.Context, id, language string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.users[id].language = language
	return nil
}

func emailService() (*Service, *memoryEmails, *time.Time) {
	store := newMemoryEmails()
	s := NewService(store, time.Hour)
	now := time.Date(2026, 11, 15, 8, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	return s, store, &now
}

func TestEmailChangeTakesEffectOnlyThroughItsLinkOnce(t *testing.T) {
	s, store, _ := emailService()
	ctx := context.Background()
	token, err := s.RequestEmailChange(ctx, "u1", " new@example.com ", "en-GB")
	if err != nil {
		t.Fatal(err)
	}
	if state, _ := s.EmailState(ctx, "u1"); state.Email != "old@example.com" || state.Pending != "new@example.com" || state.Language != "en" {
		t.Fatalf("request applied the address early: %+v", state)
	}
	if store.users["u1"].tokenHash == token || strings.Contains(store.users["u1"].tokenHash, token) {
		t.Fatal("raw token stored")
	}
	if address, _, ok := s.VerifiedEmail(ctx, "u1"); !ok || address != "old@example.com" {
		t.Fatalf("old verified address lost while waiting: %q %v", address, ok)
	}
	change, err := s.ConfirmEmail(ctx, token)
	if err != nil {
		t.Fatal(err)
	}
	if change.OldEmail != "old@example.com" || !change.OldVerified || change.NewEmail != "new@example.com" || change.Username != "alice" {
		t.Fatalf("change=%+v", change)
	}
	if address, language, ok := s.VerifiedEmail(ctx, "u1"); !ok || address != "new@example.com" || language != "en" {
		t.Fatalf("new address not verified: %q %q %v", address, language, ok)
	}
	if _, err := s.ConfirmEmail(ctx, token); !errors.Is(err, ErrEmailToken) {
		t.Fatalf("link reused: %v", err)
	}
}

func TestEmailLinkExpiresAndIsReplaced(t *testing.T) {
	s, _, now := emailService()
	ctx := context.Background()
	first, err := s.RequestEmailChange(ctx, "u2", "first@example.com", "zh")
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.RequestEmailChange(ctx, "u2", "second@example.com", "zh")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ConfirmEmail(ctx, first); !errors.Is(err, ErrEmailToken) {
		t.Fatalf("replaced link still works: %v", err)
	}
	*now = now.Add(EmailVerifyTTL)
	if _, err := s.ConfirmEmail(ctx, second); !errors.Is(err, ErrEmailToken) {
		t.Fatalf("expired link works: %v", err)
	}
	if _, _, ok := s.VerifiedEmail(ctx, "u2"); ok {
		t.Fatal("unverified account reports a verified address")
	}
	for _, bad := range []string{"", strings.Repeat("x", 200), "guess"} {
		if _, err := s.ConfirmEmail(ctx, bad); !errors.Is(err, ErrEmailToken) {
			t.Fatalf("token %q: %v", bad, err)
		}
	}
}

func TestEmailChangeRefusals(t *testing.T) {
	s, store, _ := emailService()
	ctx := context.Background()
	if _, err := s.RequestEmailChange(ctx, "u2", "OLD@example.com", "zh"); !errors.Is(err, ErrEmailTaken) {
		t.Fatalf("another account's verified address: %v", err)
	}
	if _, err := s.RequestEmailChange(ctx, "u1", "old@example.com", "zh"); !errors.Is(err, ErrEmailUnchanged) {
		t.Fatalf("same verified address: %v", err)
	}
	for _, bad := range []string{"", "not-an-address", "a@b.com\r\nBcc: x@y.z", "Name <a@b.com>"} {
		if _, err := s.RequestEmailChange(ctx, "u2", bad, "zh"); !errors.Is(err, ErrInvalidUserInput) {
			t.Fatalf("address %q: %v", bad, err)
		}
	}
	// Two accounts racing for one address: the second link fails once the
	// first is verified.
	tokenA, err := s.RequestEmailChange(ctx, "u2", "shared@example.com", "zh")
	if err != nil {
		t.Fatal(err)
	}
	store.users["u3"] = &emailRow{username: "carol"}
	tokenB, err := s.RequestEmailChange(ctx, "u3", "shared@example.com", "zh")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ConfirmEmail(ctx, tokenA); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ConfirmEmail(ctx, tokenB); !errors.Is(err, ErrEmailToken) {
		t.Fatalf("second account verified a taken address: %v", err)
	}
	store.failed = errors.New("database down")
	if _, err := s.RequestEmailChange(ctx, "u1", "x@example.com", "zh"); err == nil {
		t.Fatal("store failure ignored")
	}
	if err := s.CancelEmailChange(ctx, "u3"); err != nil {
		t.Fatal(err)
	}
	if state, _ := s.EmailState(ctx, "u3"); state.Pending != "" {
		t.Fatalf("cancel kept the pending address: %+v", state)
	}
}

func TestEmailFeaturesFailClosedWithoutTheStore(t *testing.T) {
	s := NewService(NewMemoryStore(), time.Hour)
	ctx := context.Background()
	if _, err := s.RequestEmailChange(ctx, "u", "a@example.com", "zh"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("request: %v", err)
	}
	if _, err := s.ConfirmEmail(ctx, "token"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("confirm: %v", err)
	}
	if _, _, ok := s.VerifiedEmail(ctx, "u"); ok {
		t.Fatal("verified without a store")
	}
}
