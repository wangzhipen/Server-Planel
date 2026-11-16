package auth

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/migration"
)

// inviteFake mirrors invite_postgres.go over the SQLite user store.
type inviteFake struct {
	*sqliteStore
	mu       sync.Mutex
	rows     map[string]*inviteRow
	verified map[string]string
}

type inviteRow struct {
	invite  Invite
	hash    string
	claimed bool
}

func (f *inviteFake) createInvite(_ context.Context, invite Invite, hash string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.rows[invite.ID] = &inviteRow{invite: invite, hash: hash}
	return nil
}
func (f *inviteFake) listInvites(context.Context) ([]Invite, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []Invite{}
	for _, row := range f.rows {
		out = append(out, row.invite)
	}
	return out, nil
}
func (f *inviteFake) liveLocked(hash string, now time.Time) *inviteRow {
	for _, row := range f.rows {
		if row.hash == hash && row.invite.UsedAt.IsZero() && row.invite.RevokedAt.IsZero() && !row.claimed && row.invite.ExpiresAt.After(now) {
			return row
		}
	}
	return nil
}
func (f *inviteFake) revokeInvite(_ context.Context, id string, now time.Time) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	row := f.rows[id]
	if row == nil || !row.invite.UsedAt.IsZero() || !row.invite.RevokedAt.IsZero() || row.claimed {
		return false, nil
	}
	row.invite.RevokedAt = now
	return true, nil
}
func (f *inviteFake) inviteByToken(_ context.Context, hash string, now time.Time) (Invite, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if row := f.liveLocked(hash, now); row != nil {
		return row.invite, nil
	}
	return Invite{}, ErrInviteToken
}
func (f *inviteFake) claimInvite(_ context.Context, hash string, now time.Time) (Invite, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	row := f.liveLocked(hash, now)
	if row == nil {
		return Invite{}, ErrInviteToken
	}
	row.claimed = true
	return row.invite, nil
}
func (f *inviteFake) releaseInvite(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if row := f.rows[id]; row != nil && row.invite.UsedAt.IsZero() {
		row.claimed = false
	}
	return nil
}
func (f *inviteFake) finishInvite(_ context.Context, id, userID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	row := f.rows[id]
	row.invite.UsedAt, row.invite.UsedBy = time.Unix(100, 0), userID
	return nil
}
func (f *inviteFake) markEmailVerified(_ context.Context, userID, email string, _ time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.verified[userID] = email
	return nil
}

func newInviteService(t *testing.T) (*Service, *inviteFake, *time.Time) {
	t.Helper()
	migrations, err := migration.Open(filepath.Join(t.TempDir(), "invites.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { migrations.Close() })
	seedHost(t, migrations.Database(), "web01")
	fake := &inviteFake{sqliteStore: NewSQLiteStore(migrations.Database()).(*sqliteStore), rows: map[string]*inviteRow{}, verified: map[string]string{}}
	s := NewService(fake, time.Hour)
	now := time.Now()
	s.now = func() time.Time { return now }
	return s, fake, &now
}

func TestInviteMakesOneAccountWithItsHosts(t *testing.T) {
	ctx := context.Background()
	s, fake, _ := newInviteService(t)
	invite, token, err := s.CreateInvite(ctx, "admin-id", InviteInput{Email: " New@Example.com ", Role: RoleMember, HostIDs: []string{"web01", "web01", "gone"}})
	if err != nil {
		t.Fatal(err)
	}
	if invite.Email != "New@Example.com" || invite.Level != "operate" || len(invite.HostIDs) != 2 || invite.ExpiresAt.Sub(invite.CreatedAt) != 48*time.Hour {
		t.Fatalf("invite: %+v", invite)
	}
	for _, row := range fake.rows {
		if row.hash == token || strings.Contains(row.hash, token) {
			t.Fatal("the token must be stored only as a hash")
		}
	}
	if info, err := s.InviteInfo(ctx, token); err != nil || info.Email != "New@Example.com" {
		t.Fatalf("info: %+v %v", info, err)
	}
	if _, _, err := s.AcceptInvite(ctx, token, "newbie", "short"); !errors.Is(err, ErrWeakPassword) {
		t.Fatalf("weak password: %v", err)
	}
	for _, name := range []string{"ab", "-dash", "has space", "x~deleted~y", strings.Repeat("a", 33)} {
		if _, _, err := s.AcceptInvite(ctx, token, name, "long-enough-password"); !errors.Is(err, ErrInvalidUserInput) {
			t.Fatalf("username %q: %v", name, err)
		}
	}
	user, _, err := s.AcceptInvite(ctx, token, "newbie", "long-enough-password")
	if err != nil {
		t.Fatal(err)
	}
	if user.Role != RoleMember || fake.verified[user.ID] != "New@Example.com" {
		t.Fatalf("account: %+v verified=%q", user, fake.verified[user.ID])
	}
	grants, _ := s.HostGrants(ctx, user.ID)
	if len(grants) != 1 || grants[0].HostID != "web01" || grants[0].Level != "operate" {
		t.Fatalf("grants: %+v (the removed host is skipped)", grants)
	}
	if _, _, err := s.Login(ctx, "newbie", "long-enough-password"); err != nil {
		t.Fatalf("sign-in with the new account: %v", err)
	}
	if _, _, err := s.AcceptInvite(ctx, token, "second", "long-enough-password"); !errors.Is(err, ErrInviteToken) {
		t.Fatalf("a used link made another account: %v", err)
	}
	items, _ := s.ListInvites(ctx)
	if len(items) != 1 || items[0].Status != "used" {
		t.Fatalf("list: %+v", items)
	}
}

func TestInviteFailuresGiveTheLinkBack(t *testing.T) {
	ctx := context.Background()
	s, _, now := newInviteService(t)
	if _, err := s.CreateUser(ctx, "taken", "long-enough-password", RoleMember); err != nil {
		t.Fatal(err)
	}
	_, token, err := s.CreateInvite(ctx, "admin-id", InviteInput{Email: "a@example.com", Role: RoleReadOnly, Level: "manage", Days: 1})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.AcceptInvite(ctx, token, "taken", "long-enough-password"); err == nil {
		t.Fatal("a taken username was accepted")
	}
	// The refused account gave the link back.
	user, invite, err := s.AcceptInvite(ctx, token, "reader", "long-enough-password")
	if err != nil || user.Role != RoleReadOnly || invite.Level != "view" {
		t.Fatalf("after a refused username: %+v %+v %v", user, invite, err)
	}

	// Revoked and expired links stop working.
	revoked, token2, _ := s.CreateInvite(ctx, "admin-id", InviteInput{Email: "b@example.com", Role: RoleMember})
	if err := s.RevokeInvite(ctx, revoked.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.RevokeInvite(ctx, revoked.ID); !errors.Is(err, ErrInviteToken) {
		t.Fatalf("revoking twice: %v", err)
	}
	if _, err := s.InviteInfo(ctx, token2); !errors.Is(err, ErrInviteToken) {
		t.Fatalf("revoked link: %v", err)
	}
	_, token3, _ := s.CreateInvite(ctx, "admin-id", InviteInput{Email: "c@example.com", Role: RoleMember, Days: 1})
	*now = now.Add(25 * time.Hour)
	if _, _, err := s.AcceptInvite(ctx, token3, "late", "long-enough-password"); !errors.Is(err, ErrInviteToken) {
		t.Fatalf("expired link: %v", err)
	}
	items, _ := s.ListInvites(ctx)
	status := map[string]string{}
	for _, item := range items {
		status[item.Email] = item.Status
	}
	if status["b@example.com"] != "revoked" || status["c@example.com"] != "expired" {
		t.Fatalf("statuses: %v", status)
	}

	for _, input := range []InviteInput{
		{Email: "", Role: RoleMember},
		{Email: "not-an-address", Role: RoleMember},
		{Email: "d@example.com", Role: "root"},
		{Email: "d@example.com", Role: RoleMember, Days: 8},
		{Email: "d@example.com", Role: RoleMember, Level: "owner"},
	} {
		if _, _, err := s.CreateInvite(ctx, "admin-id", input); !errors.Is(err, ErrInvalidUserInput) {
			t.Errorf("%+v: %v", input, err)
		}
	}
	for _, token := range []string{"", "nope", strings.Repeat("z", 300)} {
		if _, _, err := s.AcceptInvite(ctx, token, "someone", "long-enough-password"); !errors.Is(err, ErrInviteToken) {
			t.Errorf("token %q: %v", token, err)
		}
	}
}
