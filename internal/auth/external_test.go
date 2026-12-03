package auth

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/migration"
)

// identityFake mirrors external_postgres.go (user_identities) over the
// SQLite user store.
type identityFake struct {
	*sqliteStore
	mu    sync.Mutex
	links map[string]string // provider "\x00" subject → user id
}

func identityKey(provider, subject string) string { return provider + "\x00" + subject }

func (f *identityFake) identityOwner(ctx context.Context, provider, subject string) (string, error) {
	f.mu.Lock()
	id := f.links[identityKey(provider, subject)]
	f.mu.Unlock()
	if id == "" {
		return "", nil
	}
	if _, err := f.User(ctx, id); err != nil {
		return "", nil
	}
	return id, nil
}
func (f *identityFake) linkIdentity(_ context.Context, provider, subject, userID string, _ time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.links[identityKey(provider, subject)] = userID
	return nil
}
func (f *identityFake) touchIdentity(context.Context, string, string, time.Time) error { return nil }
func (f *identityFake) userProvider(_ context.Context, userID string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for key, id := range f.links {
		if id == userID {
			provider, _, _ := cutKey(key)
			return provider, nil
		}
	}
	return "", nil
}
func (f *identityFake) identityProviders(context.Context) (map[string]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := map[string]string{}
	for key, id := range f.links {
		provider, _, _ := cutKey(key)
		out[id] = provider
	}
	return out, nil
}
func (f *identityFake) unlinkUser(_ context.Context, userID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for key, id := range f.links {
		if id == userID {
			delete(f.links, key)
		}
	}
	return nil
}

func cutKey(key string) (string, string, bool) {
	for index := 0; index < len(key); index++ {
		if key[index] == 0 {
			return key[:index], key[index+1:], true
		}
	}
	return key, "", false
}

func newExternalService(t *testing.T) (*Service, *identityFake) {
	t.Helper()
	migrations, err := migration.Open(filepath.Join(t.TempDir(), "sso.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { migrations.Close() })
	fake := &identityFake{sqliteStore: NewSQLiteStore(migrations.Database()).(*sqliteStore), links: map[string]string{}}
	return NewService(fake, time.Hour), fake
}

func oidcIdentity(subject, username string, groups ...string) ExternalIdentity {
	return ExternalIdentity{Provider: ProviderOIDC, Subject: subject, Username: username, Groups: groups}
}

func TestExternalPolicyMapsGroups(t *testing.T) {
	policy := ExternalPolicy{
		DefaultRole: RoleReadOnly,
		GroupRoles: []GroupRole{
			{Group: "panel-admins", Role: RoleAdmin},
			{Group: "ops", Role: RoleMember},
			{Group: "broken", Role: "root"},
		},
	}
	cases := []struct {
		groups []string
		want   string
	}{
		{[]string{"Panel-Admins"}, RoleAdmin},
		{[]string{"cn=ops,ou=groups,dc=example,dc=com"}, RoleMember},
		{[]string{"ops", "panel-admins"}, RoleAdmin}, // rule order wins
		{[]string{"broken"}, RoleReadOnly},           // invalid role is skipped
		{nil, RoleReadOnly},
	}
	for _, c := range cases {
		if got, ok := policy.MapRole(c.groups); !ok || got != c.want {
			t.Fatalf("MapRole(%v) = %q, %v; want %q", c.groups, got, ok, c.want)
		}
	}
	policy.DefaultRole = ""
	if _, ok := policy.MapRole([]string{"nobody"}); ok {
		t.Fatal("no rule and no default role must refuse")
	}
	if GroupMatches("cn=opsx,ou=g", "ops") || GroupMatches("", "ops") {
		t.Fatal("group match too loose")
	}
}

func TestResolveExternalCreatesAndReusesAccount(t *testing.T) {
	ctx := context.Background()
	s, fake := newExternalService(t)
	policy := ExternalPolicy{AutoCreate: true, GroupRoles: []GroupRole{{Group: "ops", Role: RoleMember}}}

	if _, err := s.ResolveExternal(ctx, oidcIdentity("sub-1", "alice", "guests"), policy); !errors.Is(err, ErrSSONoRole) {
		t.Fatalf("unmapped groups: %v", err)
	}
	user, err := s.ResolveExternal(ctx, oidcIdentity("sub-1", "alice", "ops"), policy)
	if err != nil {
		t.Fatal(err)
	}
	if user.Username != "alice" || user.Role != RoleMember {
		t.Fatalf("created: %+v", user)
	}
	if s.AuthSource(ctx, user.ID) != ProviderOIDC {
		t.Fatal("account must be linked to OIDC")
	}
	// The random panel password is never usable.
	if _, _, _, err := s.SignIn(ctx, LoginInput{Username: "alice", Password: ""}); err == nil {
		t.Fatal("empty password signed in")
	}
	// Same subject, renamed at the provider: still the same account.
	again, err := s.ResolveExternal(ctx, oidcIdentity("sub-1", "alice2", "ops"), policy)
	if err != nil || again.ID != user.ID {
		t.Fatalf("reuse: %+v %v", again, err)
	}
	// Without SyncRole a changed group leaves the role alone.
	kept, err := s.ResolveExternal(ctx, oidcIdentity("sub-1", "alice", "guests"), policy)
	if err != nil || kept.Role != RoleMember {
		t.Fatalf("role kept: %+v %v", kept, err)
	}
	// With SyncRole the mapping applies again, and losing every group refuses.
	policy.SyncRole = true
	policy.GroupRoles = append(policy.GroupRoles, GroupRole{Group: "auditors", Role: RoleAuditor})
	synced, err := s.ResolveExternal(ctx, oidcIdentity("sub-1", "alice", "auditors"), policy)
	if err != nil || synced.Role != RoleAuditor {
		t.Fatalf("synced: %+v %v", synced, err)
	}
	if _, err := s.ResolveExternal(ctx, oidcIdentity("sub-1", "alice", "guests"), policy); !errors.Is(err, ErrSSONoRole) {
		t.Fatalf("sync without a role: %v", err)
	}
	// A disabled account stays out.
	if _, err := s.UpdateUser(ctx, user.ID, "", "disabled"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ResolveExternal(ctx, oidcIdentity("sub-1", "alice", "auditors"), policy); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("disabled: %v", err)
	}
	// Deleting the account unlinks the identity.
	if err := s.SoftDeleteUser(ctx, user.ID); err != nil {
		t.Fatal(err)
	}
	if owner, _ := fake.identityOwner(ctx, ProviderOIDC, "sub-1"); owner != "" {
		t.Fatal("deleted account still linked")
	}
}

func TestResolveExternalNeverTakesOverAdmin(t *testing.T) {
	ctx := context.Background()
	s, _ := newExternalService(t)
	admin, err := s.CreateUser(ctx, "root", "long-enough-password", RoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	local, err := s.CreateUser(ctx, "bob", "long-enough-password", RoleReadOnly)
	if err != nil {
		t.Fatal(err)
	}
	policy := ExternalPolicy{AutoCreate: true, DefaultRole: RoleMember}

	if _, err := s.ResolveExternal(ctx, oidcIdentity("sub-root", "root"), policy); !errors.Is(err, ErrSSOConflict) {
		t.Fatalf("admin name without linking: %v", err)
	}
	if _, err := s.ResolveExternal(ctx, oidcIdentity("sub-bob", "bob"), policy); !errors.Is(err, ErrSSOConflict) {
		t.Fatalf("local name without linking: %v", err)
	}
	policy.LinkExisting = true
	if _, err := s.ResolveExternal(ctx, oidcIdentity("sub-root", "root"), policy); !errors.Is(err, ErrSSOConflict) {
		t.Fatalf("admin must never be taken over: %v", err)
	}
	if s.AuthSource(ctx, admin.ID) != "" {
		t.Fatal("admin got linked")
	}
	// The local administrator still signs in with the panel password.
	if _, _, _, err := s.SignIn(ctx, LoginInput{Username: "root", Password: "long-enough-password"}); err != nil {
		t.Fatalf("local admin sign-in: %v", err)
	}
	linked, err := s.ResolveExternal(ctx, oidcIdentity("sub-bob", "bob"), policy)
	if err != nil || linked.ID != local.ID || linked.Role != RoleReadOnly {
		t.Fatalf("linked: %+v %v", linked, err)
	}
	// After linking the old panel password no longer works.
	if _, _, _, err := s.SignIn(ctx, LoginInput{Username: "bob", Password: "long-enough-password"}); err == nil {
		t.Fatal("old panel password still signs in")
	}
	// A second identity cannot claim an account another one owns.
	if _, err := s.ResolveExternal(ctx, ExternalIdentity{Provider: ProviderLDAP, Subject: "dn:uid=bob", Username: "bob"}, policy); !errors.Is(err, ErrSSOConflict) {
		t.Fatalf("second identity: %v", err)
	}
}

func TestResolveExternalNeedsAutoCreate(t *testing.T) {
	s, _ := newExternalService(t)
	ctx := context.Background()
	if _, err := s.ResolveExternal(ctx, oidcIdentity("sub-x", "carol"), ExternalPolicy{DefaultRole: RoleMember}); !errors.Is(err, ErrSSONotProvisioned) {
		t.Fatalf("no auto-create: %v", err)
	}
	for _, identity := range []ExternalIdentity{
		{Provider: "saml", Subject: "a", Username: "carol"},
		{Provider: ProviderOIDC, Subject: " ", Username: "carol"},
		{Provider: ProviderOIDC, Subject: "a", Username: "bad\x01name"},
	} {
		if _, err := s.ResolveExternal(ctx, identity, ExternalPolicy{AutoCreate: true, DefaultRole: RoleMember}); !errors.Is(err, ErrSSOInvalidIdentity) {
			t.Fatalf("%+v: %v", identity, err)
		}
	}
}

func TestSignInExternalKeepsTwoFactorAndAllowlist(t *testing.T) {
	ctx := context.Background()
	s, _ := newExternalService(t)
	policy := ExternalPolicy{AutoCreate: true, DefaultRole: RoleMember}
	session, user, _, err := s.SignInExternal(ctx, ExternalSignIn{Identity: oidcIdentity("sub-d", "dave"), Policy: policy, ClientAddress: "198.51.100.7"})
	if err != nil || session.Token == "" || user.Username != "dave" {
		t.Fatalf("sign-in: %+v %+v %v", session, user, err)
	}
	// An SSO account confirms its owner only through a recent sign-in.
	if !s.RecentlyVerified(session.Token) {
		t.Fatal("fresh SSO session should count as recently verified")
	}
	if got, err := s.ConfirmSSOReauth(ctx, session.Token, oidcIdentity("sub-d", "dave")); err != nil || got.ID != user.ID {
		t.Fatalf("reauth: %+v %v", got, err)
	}
	if _, err := s.ConfirmSSOReauth(ctx, session.Token, oidcIdentity("sub-other", "dave")); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("reauth with another identity: %v", err)
	}
}

// fakeDirectory answers like an LDAP directory with fixed accounts.
type fakeDirectory struct {
	enabled  bool
	down     bool
	policy   ExternalPolicy
	accounts map[string]string // name → password
	calls    int
}

func (d *fakeDirectory) Enabled(context.Context) bool           { return d.enabled }
func (d *fakeDirectory) Mapping(context.Context) ExternalPolicy { return d.policy }
func (d *fakeDirectory) Authenticate(_ context.Context, username, password string) (ExternalIdentity, ExternalPolicy, error) {
	d.calls++
	if d.down {
		return ExternalIdentity{}, ExternalPolicy{}, ErrDirectoryUnavailable
	}
	if want, ok := d.accounts[username]; !ok || want != password {
		return ExternalIdentity{}, ExternalPolicy{}, ErrUnauthorized
	}
	return ExternalIdentity{Provider: ProviderLDAP, Subject: "dn:uid=" + username, Username: username, Groups: []string{"cn=ops,ou=groups"}}, d.policy, nil
}

func TestDirectorySignIn(t *testing.T) {
	ctx := context.Background()
	s, _ := newExternalService(t)
	if _, err := s.CreateUser(ctx, "root", "long-enough-password", RoleAdmin); err != nil {
		t.Fatal(err)
	}
	directory := &fakeDirectory{
		enabled:  true,
		policy:   ExternalPolicy{AutoCreate: true, GroupRoles: []GroupRole{{Group: "ops", Role: RoleMember}}},
		accounts: map[string]string{"erin": "directory-secret", "root": "directory-secret"},
	}
	s.SetDirectory(directory)

	_, user, _, err := s.SignIn(ctx, LoginInput{Username: "erin", Password: "directory-secret"})
	if err != nil || user.Role != RoleMember || s.AuthSource(ctx, user.ID) != ProviderLDAP {
		t.Fatalf("directory sign-in: %+v %v", user, err)
	}
	if _, _, _, err := s.SignIn(ctx, LoginInput{Username: "erin", Password: "wrong"}); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("wrong password: %v", err)
	}
	// The local administrator never goes to the directory, even with the
	// directory's password for the same name.
	before := directory.calls
	if _, _, _, err := s.SignIn(ctx, LoginInput{Username: "root", Password: "directory-secret"}); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("admin via directory: %v", err)
	}
	if directory.calls != before {
		t.Fatal("directory asked about the local administrator")
	}
	if _, _, _, err := s.SignIn(ctx, LoginInput{Username: "root", Password: "long-enough-password"}); err != nil {
		t.Fatalf("local admin: %v", err)
	}
	// An outage is reported as such, and local accounts keep working.
	directory.down = true
	if _, _, _, err := s.SignIn(ctx, LoginInput{Username: "erin", Password: "directory-secret"}); !errors.Is(err, ErrDirectoryUnavailable) {
		t.Fatalf("outage: %v", err)
	}
	if _, _, _, err := s.SignIn(ctx, LoginInput{Username: "root", Password: "long-enough-password"}); err != nil {
		t.Fatalf("local admin during outage: %v", err)
	}
	// Directory accounts cannot change their password in the panel.
	directory.down = false
	if err := s.checkDirectoryPassword(ctx, user.ID, "erin", "directory-secret"); err != nil {
		t.Fatalf("directory password check: %v", err)
	}
	if err := s.checkDirectoryPassword(ctx, user.ID, "erin", "nope"); !errors.Is(err, ErrPasswordMismatch) {
		t.Fatalf("directory password mismatch: %v", err)
	}
}
