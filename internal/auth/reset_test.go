package auth

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// resetFake mirrors reset_postgres.go on top of the recovery fake.
type resetFake struct {
	*recoveryFake
	account   ResetAccount
	hash      string
	expires   time.Time
	password  string
	signedOut int
}

func (f *resetFake) findResetAccount(_ context.Context, login string) (ResetAccount, bool, error) {
	if strings.EqualFold(login, f.account.Username) || (f.account.Verified && strings.EqualFold(login, f.account.Email)) {
		return f.account, true, nil
	}
	return ResetAccount{}, false, nil
}
func (f *resetFake) setResetToken(_ context.Context, _ string, hash string, expires time.Time) error {
	f.hash, f.expires = hash, expires
	return nil
}
func (f *resetFake) resetTokenOwner(_ context.Context, hash string, now time.Time) (string, error) {
	if f.hash == "" || hash != f.hash || !f.expires.After(now) {
		return "", ErrResetToken
	}
	return f.account.ID, nil
}
func (f *resetFake) consumeResetToken(_ context.Context, _ string, hash string, now time.Time) (bool, error) {
	if f.hash == "" || hash != f.hash || !f.expires.After(now) {
		return false, nil
	}
	f.hash = ""
	return true, nil
}
func (f *resetFake) setPasswordChecked(_ context.Context, _ string, password string, _ bool) error {
	f.password = password
	return nil
}
func (f *resetFake) deleteSessions(context.Context, string, []string, bool, string) (int, error) {
	f.signedOut++
	return 1, nil
}
func (f *resetFake) emailState(context.Context, string) (EmailState, error) {
	return EmailState{Email: f.account.Email, VerifiedAt: time.Unix(1, 0), Language: f.account.Language}, nil
}

func newResetService(t *testing.T) (*Service, *resetFake, *time.Time, *Policy) {
	t.Helper()
	s, recovery := newRecoveryService(t)
	recovery.flags.Role = RoleMember
	fake := &resetFake{recoveryFake: recovery, account: ResetAccount{ID: "u1", Username: "alice", Role: RoleMember, Email: "alice@example.com", Language: "en", Verified: true}}
	s.store = fake
	now := time.Unix(59, 0)
	s.now = func() time.Time { return now }
	policy := DefaultPolicy()
	s.SetPolicySource(func(context.Context) Policy { return policy })
	return s, fake, &now, &policy
}

func TestPasswordResetRequestRevealsNothing(t *testing.T) {
	ctx := context.Background()
	s, fake, _, policy := newResetService(t)
	for _, login := range []string{"", "nobody", "nobody@example.com", strings.Repeat("a", 300)} {
		if _, ok, err := s.RequestPasswordReset(ctx, login); ok || err != nil {
			t.Fatalf("%q: ok=%v err=%v", login, ok, err)
		}
	}
	fake.account.Verified = false
	if _, ok, _ := s.RequestPasswordReset(ctx, "alice"); ok {
		t.Fatal("an unverified address must get no link")
	}
	fake.account.Verified = true
	fake.account.Role = RoleAdmin
	policy.AdminEmailResetDisabled = true
	if _, ok, _ := s.RequestPasswordReset(ctx, "alice"); ok {
		t.Fatal("the policy keeps administrators to the command line")
	}
	policy.AdminEmailResetDisabled = false
	for i := 0; i < resetPerAccount; i++ {
		if _, ok, err := s.RequestPasswordReset(ctx, "ALICE@example.com"); !ok || err != nil {
			t.Fatalf("request %d: %v %v", i, ok, err)
		}
	}
	if _, ok, _ := s.RequestPasswordReset(ctx, "alice"); ok {
		t.Fatal("too many requests for one account")
	}
}

func TestPasswordResetLinkWorksOnceAndEndsSessions(t *testing.T) {
	ctx := context.Background()
	s, fake, now, _ := newResetService(t)
	mail, ok, err := s.RequestPasswordReset(ctx, "alice")
	if !ok || err != nil || mail.To != "alice@example.com" || mail.Language != "en" || mail.Token == "" {
		t.Fatalf("mail: %+v %v %v", mail, ok, err)
	}
	if fake.hash == mail.Token || strings.Contains(fake.hash, mail.Token) {
		t.Fatal("the token must be stored only as a hash")
	}
	info, err := s.PasswordResetInfo(ctx, mail.Token)
	if err != nil || info.Username != "alice" || info.NeedsCode {
		t.Fatalf("info: %+v %v", info, err)
	}
	if _, err := s.ResetPassword(ctx, mail.Token, "short", ""); !errors.Is(err, ErrWeakPassword) {
		t.Fatalf("weak password: %v", err)
	}
	done, err := s.ResetPassword(ctx, mail.Token, "a-much-longer-password", "")
	if err != nil || done.Username != "alice" || done.To != "alice@example.com" {
		t.Fatalf("reset: %+v %v", done, err)
	}
	if fake.password != "a-much-longer-password" || fake.signedOut != 1 {
		t.Fatalf("password %q, sign-outs %d", fake.password, fake.signedOut)
	}
	if _, err := s.ResetPassword(ctx, mail.Token, "another-long-password", ""); !errors.Is(err, ErrResetToken) {
		t.Fatalf("second use: %v", err)
	}

	// A link expires after 15 minutes.
	mail, _, _ = s.RequestPasswordReset(ctx, "alice")
	*now = now.Add(PasswordResetTTL + time.Second)
	if _, err := s.PasswordResetInfo(ctx, mail.Token); !errors.Is(err, ErrResetToken) {
		t.Fatalf("expired info: %v", err)
	}
	if _, err := s.ResetPassword(ctx, mail.Token, "another-long-password", ""); !errors.Is(err, ErrResetToken) {
		t.Fatalf("expired reset: %v", err)
	}
	for _, token := range []string{"", "x", strings.Repeat("y", 200)} {
		if _, err := s.ResetPassword(ctx, token, "another-long-password", ""); !errors.Is(err, ErrResetToken) {
			t.Fatalf("token %q: %v", token, err)
		}
	}
}

func TestPasswordResetStillNeedsTheSecondFactor(t *testing.T) {
	ctx := context.Background()
	s, fake, _, policy := newResetService(t)
	codes, err := s.EnableMFA(ctx, "u1", "287082")
	if err != nil {
		t.Fatal(err)
	}
	mail, _, _ := s.RequestPasswordReset(ctx, "alice")
	if info, _ := s.PasswordResetInfo(ctx, mail.Token); !info.NeedsCode {
		t.Fatal("the page must ask for a code")
	}
	if _, err := s.ResetPassword(ctx, mail.Token, "a-much-longer-password", ""); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("no code: %v", err)
	}
	for i := 1; i < resetCodeAttempts-1; i++ {
		if _, err := s.ResetPassword(ctx, mail.Token, "a-much-longer-password", "000000"); !errors.Is(err, ErrInvalidCode) {
			t.Fatalf("wrong code %d: %v", i, err)
		}
	}
	if _, err := s.ResetPassword(ctx, mail.Token, "a-much-longer-password", "abcde-fghjk"); !errors.Is(err, ErrResetToken) {
		t.Fatalf("the fifth wrong code must end the link: %v", err)
	}
	if fake.password != "" {
		t.Fatal("no password may be set without the second factor")
	}

	mail, _, _ = s.RequestPasswordReset(ctx, "alice")
	done, err := s.ResetPassword(ctx, mail.Token, "a-much-longer-password", codes[0])
	if err != nil || !done.UsedRecoveryCode {
		t.Fatalf("with a recovery code: %+v %v", done, err)
	}

	// Turning the policy on after a link went out stops that link.
	fake.account.Role, fake.flags.Role = RoleAdmin, RoleAdmin
	mail, _, _ = s.RequestPasswordReset(ctx, "alice")
	policy.AdminEmailResetDisabled = true
	if _, err := s.ResetPassword(ctx, mail.Token, "yet-another-password", codes[1]); !errors.Is(err, ErrResetToken) {
		t.Fatalf("administrator after the policy changed: %v", err)
	}
}
func (f *resetFake) emailTaken(context.Context, string, string) (bool, error) { return false, nil }
func (f *resetFake) setPendingEmail(context.Context, string, string, string, time.Time) error {
	return nil
}
func (f *resetFake) clearPendingEmail(context.Context, string) error { return nil }
func (f *resetFake) confirmEmail(context.Context, string, time.Time) (EmailChange, error) {
	return EmailChange{}, ErrEmailToken
}
func (f *resetFake) setMailLanguage(context.Context, string, string) error { return nil }
