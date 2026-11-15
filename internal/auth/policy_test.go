package auth

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestTOTPMatchesRFC6238Vector(t *testing.T) {
	// RFC 6238 appendix B, SHA-1 secret "12345678901234567890", T=59s.
	secret := totpEncoding.EncodeToString([]byte("12345678901234567890"))
	code, err := totpCode(secret, 59/30)
	if err != nil || code != "287082" {
		t.Fatalf("code %q err %v", code, err)
	}
	if !verifyTOTP(secret, "287 082", time.Unix(59, 0)) {
		t.Fatal("current step with a space should verify")
	}
	if !verifyTOTP(secret, "287082", time.Unix(59+30, 0)) {
		t.Fatal("previous step should be accepted for clock skew")
	}
	if verifyTOTP(secret, "287082", time.Unix(59+90, 0)) {
		t.Fatal("stale code must be rejected")
	}
	if !strings.HasPrefix(totpURL("Server Panel", "ops", secret), "otpauth://totp/Server%20Panel:ops?") {
		t.Fatal("otpauth URL label")
	}
}

func TestTOTPCodeCannotBeReplayed(t *testing.T) {
	secret := totpEncoding.EncodeToString([]byte("12345678901234567890"))
	now := time.Unix(59, 0)
	s := &Service{now: func() time.Time { return now }}
	if !s.claimTOTP("u1", secret, "287082") {
		t.Fatal("first use should be accepted")
	}
	if s.claimTOTP("u1", secret, "287082") {
		t.Fatal("the same code must not sign in twice")
	}
	if !s.claimTOTP("u2", secret, "287082") {
		t.Fatal("another account has its own steps")
	}
	// An older step inside the skew window is refused after a newer one.
	now = time.Unix(59+30, 0)
	next, _ := totpCode(secret, 89/30)
	if !s.claimTOTP("u1", secret, next) {
		t.Fatal("the next step should be accepted")
	}
	if s.claimTOTP("u1", secret, "287082") {
		t.Fatal("an earlier step must be refused after a later one")
	}
	if s.claimTOTP("u1", secret, "000000") {
		t.Fatal("a wrong code must be refused")
	}
}

func TestPolicyPasswordRules(t *testing.T) {
	policy := Policy{PasswordMinLength: 10, PasswordRequireMixed: true}.Normalize()
	for _, weak := range []string{"short1", "onlyletters", "1234567890"} {
		if err := policy.CheckPassword(weak); !errors.Is(err, ErrWeakPassword) {
			t.Fatalf("%q accepted: %v", weak, err)
		}
	}
	if err := policy.CheckPassword("letters1234"); err != nil {
		t.Fatal(err)
	}
	if (Policy{PasswordMinLength: 2}).Normalize().PasswordMinLength != 8 {
		t.Fatal("minimum length is clamped to 8")
	}
}

func TestPolicyAddressAllowlist(t *testing.T) {
	policy := Policy{AllowedNetworks: []string{"10.0.0.0/8", " 203.0.113.7 "}}.Normalize()
	cases := map[string]bool{"10.2.3.4": true, "203.0.113.7": true, "198.51.100.1": false, "127.0.0.1": true, "": false}
	for address, want := range cases {
		if got := policy.AddressAllowed(address); got != want {
			t.Fatalf("%q allowed=%v want %v", address, got, want)
		}
	}
	if !(Policy{}).AddressAllowed("198.51.100.1") {
		t.Fatal("empty allowlist allows everyone")
	}
	if err := ValidateNetworks([]string{"10.0.0.0/33"}); err == nil {
		t.Fatal("invalid CIDR accepted")
	}
}

func TestSignInWithoutAccountStoreKeepsLegacyBehaviour(t *testing.T) {
	store := NewMemoryStore()
	store.AddUser(User{ID: "u1", Username: "ops", Role: RoleMember, Password: "correct-horse", Enabled: true})
	service := NewService(store, time.Hour)
	service.SetPolicySource(func(context.Context) Policy {
		return Policy{AllowedNetworks: []string{"192.0.2.0/24"}}
	})
	if _, _, _, err := service.SignIn(context.Background(), LoginInput{Username: "ops", Password: "correct-horse", ClientAddress: "198.51.100.9"}); !errors.Is(err, ErrAddressDenied) {
		t.Fatalf("address outside allowlist: %v", err)
	}
	session, user, pending, err := service.SignIn(context.Background(), LoginInput{Username: "ops", Password: "correct-horse", ClientAddress: "192.0.2.5"})
	if err != nil || pending != "" || user.ID != "u1" || session.Token == "" {
		t.Fatalf("sign-in: %v %q %+v", err, pending, user)
	}
	if !session.ExpiresAt.After(time.Now().Add(119 * time.Minute)) {
		t.Fatal("session lifetime should follow the policy default of 120 minutes")
	}
	if _, _, _, err := service.SignIn(context.Background(), LoginInput{Username: "ops", Password: "wrong", ClientAddress: "192.0.2.5"}); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("wrong password: %v", err)
	}
}

func TestBatchUsersRefusesOwnAccountAndBadAction(t *testing.T) {
	service := NewService(NewMemoryStore(), time.Hour)
	if _, err := service.BatchUsers(context.Background(), "me", "explode", []string{"x"}); !errors.Is(err, ErrInvalidUserInput) {
		t.Fatalf("bad action: %v", err)
	}
	results, err := service.BatchUsers(context.Background(), "me", "disable", []string{"me"})
	if err != nil || len(results) != 1 || results[0].Success {
		t.Fatalf("own account must not change: %+v %v", results, err)
	}
}
