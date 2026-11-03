package auth

import (
	"context"
	"errors"
	"testing"
	"time"
)

type identityPolicyStore struct {
	Store
	accountStore
	flags   accountFlags
	failure error
}

func (s *identityPolicyStore) accountFlags(context.Context, string) (accountFlags, error) {
	return s.flags, s.failure
}

func TestIdentityRejectsAccountPolicyReadFailure(t *testing.T) {
	ctx := context.Background()
	m := NewMemoryStore()
	m.AddUser(User{ID: "u", Username: "user", Role: RoleAdmin, Password: "fixture", Enabled: true})
	store := &identityPolicyStore{Store: m}
	s := NewService(store, time.Hour)
	session, _, err := s.Login(ctx, "user", "fixture")
	if err != nil {
		t.Fatal(err)
	}
	store.failure = errors.New("policy store unavailable")
	if _, err := s.User(ctx, "u"); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("token/task identity=%v", err)
	}
	if _, err := s.CurrentUser(ctx, session.Token); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("browser identity=%v", err)
	}
}
func (s *identityPolicyStore) touchSession(context.Context, string, time.Time, time.Time) error {
	return nil
}
func (s *identityPolicyStore) createSessionWithMeta(ctx context.Context, v Session, _, _ string) error {
	return s.Store.CreateSession(ctx, v)
}

func TestTaskAndTokenIdentityHasSameRestrictionsAsBrowser(t *testing.T) {
	for _, mode := range []string{"password", "expired", "mfa"} {
		t.Run(mode, func(t *testing.T) {
			ctx := context.Background()
			m := NewMemoryStore()
			m.AddUser(User{ID: "u", Username: "user", Role: RoleAdmin, Password: "fixture", Enabled: true})
			store := &identityPolicyStore{Store: m, flags: accountFlags{MustChangePassword: mode == "password", PasswordChangedAt: time.Now().Add(-48 * time.Hour)}}
			s := NewService(store, time.Hour)
			s.SetPolicySource(func(context.Context) Policy {
				p := Policy{RequireMFAForAdmins: mode == "mfa"}
				if mode == "expired" {
					p.PasswordExpiryDays = 1
				}
				return p
			})
			session, _, err := s.Login(ctx, "user", "fixture")
			if err != nil {
				t.Fatal(err)
			}
			browser, err := s.CurrentUser(ctx, session.Token)
			if err != nil {
				t.Fatal(err)
			}
			other, err := s.User(ctx, "u")
			if err != nil {
				t.Fatal(err)
			}
			if other.MustChangePassword != browser.MustChangePassword || other.MFASetupRequired != browser.MFASetupRequired || !(other.MustChangePassword || other.MFASetupRequired) {
				t.Fatalf("browser=%+v other=%+v", browser, other)
			}
		})
	}
}
