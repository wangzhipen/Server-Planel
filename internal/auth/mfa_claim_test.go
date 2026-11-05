package auth

import (
	"context"
	"errors"
	"testing"
	"time"
)

type claimedMFAStore struct {
	*identityPolicyStore
	entered, release chan struct{}
}

func (s *claimedMFAStore) accountFlags(context.Context, string) (accountFlags, error) {
	select {
	case s.entered <- struct{}{}:
	default:
	}
	<-s.release
	return s.flags, nil
}
func (s *claimedMFAStore) clearLoginFailures(context.Context, string) error { return nil }

func TestMFAChallengeHasOnlyOneConcurrentConsumer(t *testing.T) {
	m := NewMemoryStore()
	m.AddUser(User{ID: "mfa-user", Username: "fixture", Role: "admin", Enabled: true})
	secret := totpEncoding.EncodeToString([]byte("12345678901234567890"))
	store := &claimedMFAStore{identityPolicyStore: &identityPolicyStore{Store: m, flags: accountFlags{MFAEnabled: true, SealedTOTP: "plain:" + secret}}, entered: make(chan struct{}, 1), release: make(chan struct{})}
	s := NewService(store, time.Hour)
	s.now = func() time.Time { return time.Unix(59, 0) }
	token, err := s.newPending(pendingMFA{userID: "mfa-user", clientIP: "192.0.2.1", expires: time.Unix(119, 0)})
	if err != nil {
		t.Fatal(err)
	}
	finished := make(chan error, 1)
	go func() {
		_, _, err := s.CompleteMFA(context.Background(), token, "287082", "192.0.2.1")
		finished <- err
	}()
	select {
	case <-store.entered:
	case <-time.After(time.Second):
		t.Fatal("first consumer did not enter")
	}
	duplicateResult := make(chan error, 1)
	go func() {
		_, _, err := s.CompleteMFA(context.Background(), token, "287082", "192.0.2.1")
		duplicateResult <- err
	}()
	var duplicate error
	select {
	case duplicate = <-duplicateResult:
	case <-time.After(time.Second):
		close(store.release)
		t.Fatal("concurrent consumer reached credential verification instead of rejecting the claimed challenge")
	}
	close(store.release)
	if err := <-finished; err != nil {
		t.Fatal(err)
	}
	if !errors.Is(duplicate, ErrUnauthorized) {
		t.Fatalf("second consumer: %v", duplicate)
	}
	if _, _, err := s.CompleteMFA(context.Background(), token, "287082", "192.0.2.1"); !errors.Is(err, ErrUnauthorized) {
		t.Fatal("challenge replayed")
	}
}

func TestConcurrentAdminRemovalKeepsOneAdministrator(t *testing.T) {
	for _, action := range []string{"disable", "demote", "delete"} {
		t.Run(action, func(t *testing.T) {
			s, db := openUsersDB(t)
			ctx := context.Background()
			first, err := s.CreateUser(ctx, "first", "fixture-password", "admin")
			if err != nil {
				t.Fatal(err)
			}
			second, err := s.CreateUser(ctx, "second", "fixture-password", "admin")
			if err != nil {
				t.Fatal(err)
			}
			other := NewService(NewSQLiteStore(db), time.Hour)
			start := make(chan struct{})
			out := make(chan error, 2)
			for i, id := range []string{first.ID, second.ID} {
				svc := []*Service{s, other}[i]
				go func() {
					<-start
					var err error
					switch action {
					case "delete":
						err = svc.SoftDeleteUser(ctx, id)
					case "demote":
						_, err = svc.UpdateUser(ctx, id, "member", "")
					default:
						_, err = svc.UpdateUser(ctx, id, "", "disabled")
					}
					out <- err
				}()
			}
			close(start)
			a, b := <-out, <-out
			if !((a == nil && errors.Is(b, ErrLastAdmin)) || (b == nil && errors.Is(a, ErrLastAdmin))) {
				t.Fatalf("outcomes: %v %v", a, b)
			}
			count, err := s.store.(*sqliteStore).countActiveAdmins(ctx)
			if err != nil || count != 1 {
				t.Fatalf("administrators=%d err=%v", count, err)
			}
		})
	}
}
