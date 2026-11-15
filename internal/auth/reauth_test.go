package auth

import (
	"context"
	"errors"
	"testing"
	"time"
)

func reauthFixture(t *testing.T, mfa bool) (*Service, *memoryStore, string) {
	t.Helper()
	m := NewMemoryStore()
	m.AddUser(User{ID: "u1", Username: "owner", Password: "right-password", Role: "admin", Enabled: true})
	flags := accountFlags{Username: "owner"}
	if mfa {
		flags.MFAEnabled = true
		flags.SealedTOTP = "plain:" + totpEncoding.EncodeToString([]byte("12345678901234567890"))
	}
	s := NewService(&identityPolicyStore{Store: m, flags: flags}, time.Hour)
	now := time.Unix(59, 0)
	s.now = func() time.Time { return now }
	token := "session-token"
	if err := m.CreateSession(context.Background(), Session{Token: tokenKey(token), UserID: "u1", ExpiresAt: now.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	return s, m, token
}

func TestReauthenticateOpensTheWindow(t *testing.T) {
	ctx := context.Background()
	s, _, token := reauthFixture(t, true)
	if s.RecentlyVerified(token) {
		t.Fatal("a session from before a restart is not verified")
	}
	if err := s.Reauthenticate(ctx, "u1", token, "right-password", ""); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("two-factor accounts need a code: %v", err)
	}
	if err := s.Reauthenticate(ctx, "u1", token, "right-password", "287082"); err != nil {
		t.Fatal(err)
	}
	if !s.RecentlyVerified(token) {
		t.Fatal("confirmed session should be verified")
	}
	base := s.now()
	s.now = func() time.Time { return base.Add(ReauthWindow + time.Second) }
	if s.RecentlyVerified(token) {
		t.Fatal("the window must close")
	}
	if err := s.Reauthenticate(ctx, "other", token, "right-password", "287082"); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("another user's session: %v", err)
	}
}

func TestReauthenticateEndsTheSessionAfterFiveWrongAnswers(t *testing.T) {
	ctx := context.Background()
	s, m, token := reauthFixture(t, false)
	for i := 1; i < reauthMaxFailures; i++ {
		if err := s.Reauthenticate(ctx, "u1", token, "wrong", ""); !errors.Is(err, ErrUnauthorized) {
			t.Fatalf("attempt %d: %v", i, err)
		}
	}
	if err := s.Reauthenticate(ctx, "u1", token, "wrong", ""); !errors.Is(err, ErrReauthLimit) {
		t.Fatalf("fifth wrong answer: %v", err)
	}
	if _, err := m.Session(ctx, tokenKey(token)); err == nil {
		t.Fatal("the session must be gone")
	}
	if err := s.Reauthenticate(ctx, "u1", token, "right-password", ""); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("ended session: %v", err)
	}
}
