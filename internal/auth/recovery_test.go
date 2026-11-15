package auth

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

// recoveryFake mirrors recovery_postgres.go: one entry per unused code.
type recoveryFake struct {
	*identityPolicyStore
	mu    sync.Mutex
	codes map[string]map[string]bool
}

func (f *recoveryFake) replaceRecoveryCodes(_ context.Context, id string, hashes []string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	set := map[string]bool{}
	for _, hash := range hashes {
		set[hash] = true
	}
	f.codes[id] = set
	return nil
}

func (f *recoveryFake) consumeRecoveryCode(_ context.Context, id, hash string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.codes[id][hash] {
		return false, nil
	}
	delete(f.codes[id], hash)
	return true, nil
}

func (f *recoveryFake) recoveryCodesLeft(_ context.Context, id string) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.codes[id]), nil
}

func (f *recoveryFake) setTOTP(_ context.Context, _ string, sealed string, enabled bool) error {
	f.flags.SealedTOTP, f.flags.MFAEnabled = sealed, enabled
	return nil
}
func (f *recoveryFake) recordLoginFailure(context.Context, string, int, time.Duration) (bool, error) {
	return false, nil
}
func (f *recoveryFake) clearLoginFailures(context.Context, string) error { return nil }

func newRecoveryService(t *testing.T) (*Service, *recoveryFake) {
	t.Helper()
	m := NewMemoryStore()
	m.AddUser(User{ID: "u1", Username: "alice", Role: RoleMember, Password: "fixture", Enabled: true})
	secret := totpEncoding.EncodeToString([]byte("12345678901234567890"))
	fake := &recoveryFake{identityPolicyStore: &identityPolicyStore{Store: m, flags: accountFlags{Username: "alice", SealedTOTP: "plain:" + secret}}, codes: map[string]map[string]bool{}}
	s := NewService(fake, time.Hour)
	s.now = func() time.Time { return time.Unix(59, 0) }
	return s, fake
}

func signInWith(t *testing.T, s *Service, code string) (Session, error) {
	t.Helper()
	token, err := s.newPending(pendingMFA{userID: "u1", clientIP: "192.0.2.1", expires: time.Unix(119, 0)})
	if err != nil {
		t.Fatal(err)
	}
	session, _, err := s.CompleteMFA(context.Background(), token, code, "192.0.2.1")
	return session, err
}

func TestRecoveryCodesStandInForTheAuthenticatorOnce(t *testing.T) {
	ctx := context.Background()
	s, _ := newRecoveryService(t)
	codes, err := s.EnableMFA(ctx, "u1", "287082")
	if err != nil {
		t.Fatal(err)
	}
	if len(codes) != RecoveryCodeCount {
		t.Fatalf("codes: %v", codes)
	}
	shape := regexp.MustCompile(`^[a-hjkmnp-z2-9]{5}-[a-hjkmnp-z2-9]{5}$`)
	seen := map[string]bool{}
	for _, code := range codes {
		if !shape.MatchString(code) || seen[code] {
			t.Fatalf("code %q (shape or repeat)", code)
		}
		seen[code] = true
	}
	if left, _ := s.RecoveryCodesLeft(ctx, "u1"); left != RecoveryCodeCount {
		t.Fatalf("left after enable: %d", left)
	}

	// Typed loosely: upper case, spaces instead of the dash.
	typed := strings.ToUpper(strings.Replace(codes[0], "-", " ", 1))
	if _, err := signInWith(t, s, typed); err != nil {
		t.Fatalf("sign-in with a recovery code: %v", err)
	}
	if left, _ := s.RecoveryCodesLeft(ctx, "u1"); left != RecoveryCodeCount-1 {
		t.Fatalf("left after use: %d", left)
	}
	if _, err := signInWith(t, s, codes[0]); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("a used code must not work again: %v", err)
	}
	if _, err := signInWith(t, s, "abcde-fghjk"); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("an unknown code: %v", err)
	}

	// The identity check takes one too.
	session, err := signInWith(t, s, codes[1])
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Reauthenticate(ctx, "u1", session.Token, "fixture", codes[2]); err != nil {
		t.Fatalf("identity check with a recovery code: %v", err)
	}
	if err := s.Reauthenticate(ctx, "u1", session.Token, "fixture", codes[2]); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("identity check reused a code: %v", err)
	}

	// A new set voids the old one.
	fresh, err := s.RegenerateRecoveryCodes(ctx, "u1")
	if err != nil || len(fresh) != RecoveryCodeCount {
		t.Fatalf("regenerate: %v %v", fresh, err)
	}
	if _, err := signInWith(t, s, codes[3]); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("an old code after regenerating: %v", err)
	}
	if _, err := signInWith(t, s, fresh[0]); err != nil {
		t.Fatalf("a new code: %v", err)
	}

	// Turning two-factor off removes them; none can be made without it.
	if err := s.DisableMFA(ctx, "u1", "fixture"); err != nil {
		t.Fatal(err)
	}
	if left, _ := s.RecoveryCodesLeft(ctx, "u1"); left != 0 {
		t.Fatalf("left after disable: %d", left)
	}
	if _, err := s.RegenerateRecoveryCodes(ctx, "u1"); !errors.Is(err, ErrInvalidUserInput) {
		t.Fatalf("regenerate with two-factor off: %v", err)
	}
}

func TestAdministratorResetRemovesRecoveryCodes(t *testing.T) {
	ctx := context.Background()
	s, fake := newRecoveryService(t)
	if _, err := s.EnableMFA(ctx, "u1", "287082"); err != nil {
		t.Fatal(err)
	}
	if err := s.ResetMFA(ctx, "u1"); err != nil {
		t.Fatal(err)
	}
	if left, _ := s.RecoveryCodesLeft(ctx, "u1"); left != 0 || fake.flags.MFAEnabled {
		t.Fatalf("after reset: %d codes, mfa %v", left, fake.flags.MFAEnabled)
	}
}

func TestRecoveryCodeShape(t *testing.T) {
	for code, want := range map[string]bool{"abcde-23456": true, " ABCDE 23456 ": true, "abcde23456": true, "123456": false, "abcde-2345o": false, "abcde-234561": false, "": false} {
		if IsRecoveryCode(code) != want {
			t.Errorf("IsRecoveryCode(%q) = %v", code, !want)
		}
	}
}
