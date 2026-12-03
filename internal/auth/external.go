package auth

// Accounts that sign in through an outside identity provider: OIDC single
// sign-on and an LDAP directory (internal/sso holds the protocol side).
//
// An outside identity (provider + subject) is linked to one panel account in
// user_identities. Such an account keeps the panel's roles, host grants,
// audit trail, address allowlist, lockout and two-factor step; only the
// first factor comes from outside. Its local password is random and never
// shown, so it cannot sign in with a panel password, and local accounts
// (the bootstrap administrator above all) keep signing in with theirs when
// the provider is down or misconfigured.

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"strings"
	"time"
)

// Providers of outside identities.
const (
	ProviderOIDC = "oidc"
	ProviderLDAP = "ldap"
)

var (
	// ErrExternalAccount: the account signs in through single sign-on or the
	// directory, so its password is not the panel's to change.
	ErrExternalAccount = errors.New("this account signs in through single sign-on or the directory; its password is managed there")
	// ErrSSONoRole: no group rule matched and there is no default role.
	ErrSSONoRole = errors.New("no panel role is mapped to this account's groups")
	// ErrSSONotProvisioned: the account does not exist and automatic
	// creation is off.
	ErrSSONotProvisioned = errors.New("no panel account is linked to this identity and automatic account creation is off")
	// ErrSSOConflict: a local account already uses the name and linking
	// existing accounts is off (or the account is an administrator).
	ErrSSOConflict = errors.New("a local account already uses this name")
	// ErrSSOInvalidIdentity: the provider gave no usable subject or name.
	ErrSSOInvalidIdentity = errors.New("the identity provider returned no usable user name")
	// ErrDirectoryUnavailable: the directory could not be reached; local
	// accounts still sign in.
	ErrDirectoryUnavailable = errors.New("the directory service is unavailable")
	// ErrSSOReauth: an SSO account without panel two-factor confirms its
	// identity through the provider again, not with a password.
	ErrSSOReauth = errors.New("confirm your identity through single sign-on")
)

// ExternalIdentity is what a provider said about the person signing in.
type ExternalIdentity struct {
	Provider string
	// Subject is the provider's stable id for the person (OIDC "sub", the
	// directory login name).
	Subject     string
	Username    string
	DisplayName string
	Email       string
	Groups      []string
}

// GroupRole maps a provider group to a panel role. Rules are checked in
// order and the first match wins.
type GroupRole struct {
	Group string `json:"group"`
	Role  string `json:"role"`
}

// ExternalPolicy says what to do with an identity the provider accepted.
type ExternalPolicy struct {
	// AutoCreate makes a panel account on the first sign-in.
	AutoCreate bool
	// DefaultRole is the role when no group rule matches; empty refuses
	// the sign-in.
	DefaultRole string
	GroupRoles  []GroupRole
	// SyncRole sets the mapped role again at every sign-in; otherwise the
	// role is only set when the account is made and administrators manage
	// it afterwards.
	SyncRole bool
	// LinkExisting lets the first sign-in take over a local account with
	// the same name. Administrator accounts are never taken over.
	LinkExisting bool
}

// Directory checks a user name and password against an LDAP directory.
// Authenticate returns ErrUnauthorized for a wrong name or password and
// ErrDirectoryUnavailable when the directory cannot be asked.
type Directory interface {
	Enabled(ctx context.Context) bool
	// Mapping is the account policy the directory's sign-ins use.
	Mapping(ctx context.Context) ExternalPolicy
	Authenticate(ctx context.Context, username, password string) (ExternalIdentity, ExternalPolicy, error)
}

// SetDirectory installs the LDAP directory consulted by password sign-in.
func (s *Service) SetDirectory(directory Directory) { s.directory = directory }

// identityStore keeps the links between outside identities and accounts
// (user_identities, PostgreSQL only; other stores have no SSO).
type identityStore interface {
	// identityOwner returns the live account linked to the identity, or "".
	identityOwner(ctx context.Context, provider, subject string) (string, error)
	linkIdentity(ctx context.Context, provider, subject, userID string, now time.Time) error
	touchIdentity(ctx context.Context, provider, subject string, now time.Time) error
	// userProvider returns the provider an account is linked to, or "".
	userProvider(ctx context.Context, userID string) (string, error)
	// identityProviders maps every linked account to its provider.
	identityProviders(ctx context.Context) (map[string]string, error)
	unlinkUser(ctx context.Context, userID string) error
}

func (s *Service) identities() (identityStore, error) {
	if s == nil {
		return nil, ErrUnavailable
	}
	store, ok := s.store.(identityStore)
	if !ok {
		return nil, ErrUnavailable
	}
	return store, nil
}

// SSOSupported reports whether the store can link outside identities.
func (s *Service) SSOSupported() bool {
	_, err := s.identities()
	return err == nil
}

// AuthSource is "oidc" or "ldap" for an account linked to an outside
// identity and "" for a local account.
func (s *Service) AuthSource(ctx context.Context, userID string) string {
	store, err := s.identities()
	if err != nil || userID == "" {
		return ""
	}
	provider, err := store.userProvider(ctx, userID)
	if err != nil {
		return ""
	}
	return provider
}

// MapRole applies the group rules; ok is false when nothing matches and
// there is no default role.
func (p ExternalPolicy) MapRole(groups []string) (string, bool) {
	for _, rule := range p.GroupRoles {
		want := strings.TrimSpace(rule.Group)
		if want == "" || !validRole(rule.Role) {
			continue
		}
		for _, group := range groups {
			if GroupMatches(group, want) {
				return rule.Role, true
			}
		}
	}
	if validRole(p.DefaultRole) {
		return p.DefaultRole, true
	}
	return "", false
}

// GroupMatches compares a provider group with a rule, ignoring case. A
// directory group given as a DN ("cn=ops,ou=groups,dc=example,dc=com")
// also matches its first value ("ops").
func GroupMatches(group, rule string) bool {
	group, rule = strings.TrimSpace(group), strings.TrimSpace(rule)
	if group == "" || rule == "" {
		return false
	}
	if strings.EqualFold(group, rule) {
		return true
	}
	if first, _, ok := strings.Cut(group, ","); ok {
		if _, value, ok := strings.Cut(first, "="); ok && strings.EqualFold(strings.TrimSpace(value), rule) {
			return true
		}
	}
	return false
}

func randomPassword() (string, error) {
	raw := make([]byte, 33)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

// ResolveExternal finds or makes the account for an identity the provider
// accepted and applies the role mapping. It never touches a local
// administrator: those stay the way back in.
func (s *Service) ResolveExternal(ctx context.Context, identity ExternalIdentity, policy ExternalPolicy) (User, error) {
	store, err := s.identities()
	if err != nil {
		return User{}, err
	}
	identity.Provider = strings.TrimSpace(identity.Provider)
	identity.Subject = strings.TrimSpace(identity.Subject)
	identity.Username = strings.TrimSpace(identity.Username)
	if (identity.Provider != ProviderOIDC && identity.Provider != ProviderLDAP) || identity.Subject == "" || len(identity.Subject) > 255 {
		return User{}, ErrSSOInvalidIdentity
	}
	role, mapped := policy.MapRole(identity.Groups)
	now := s.now()
	ownerID, err := store.identityOwner(ctx, identity.Provider, identity.Subject)
	if err != nil {
		return User{}, err
	}
	if ownerID != "" {
		user, err := s.store.User(ctx, ownerID)
		if err != nil {
			return User{}, ErrUnauthorized
		}
		if !user.Enabled {
			return User{}, ErrUnauthorized
		}
		if policy.SyncRole {
			if !mapped {
				return User{}, ErrSSONoRole
			}
			if role != user.Role {
				if _, err := s.UpdateUser(ctx, user.ID, role, ""); err != nil {
					return User{}, err
				}
				user.Role = role
			}
		}
		_ = store.touchIdentity(ctx, identity.Provider, identity.Subject, now)
		s.syncExternalProfile(ctx, user.ID, identity)
		return user, nil
	}
	if !validUsername(identity.Username) {
		return User{}, ErrSSOInvalidIdentity
	}
	if existing, err := s.store.UserByUsername(ctx, identity.Username); err == nil {
		// Never take over an administrator or an account another identity
		// already owns: the local administrator is the way back in.
		if !policy.LinkExisting || existing.Role == RoleAdmin {
			return User{}, ErrSSOConflict
		}
		if provider, err := store.userProvider(ctx, existing.ID); err != nil || provider != "" {
			return User{}, ErrSSOConflict
		}
		if !existing.Enabled {
			return User{}, ErrUnauthorized
		}
		if policy.SyncRole {
			if !mapped {
				return User{}, ErrSSONoRole
			}
		}
		if policy.SyncRole && role != existing.Role {
			if _, err := s.UpdateUser(ctx, existing.ID, role, ""); err != nil {
				return User{}, err
			}
			existing.Role = role
		}
		// The panel password goes first: from now on the provider signs it
		// in, and a link that left the old password working would keep a
		// second way in that the provider cannot switch off.
		if err := s.retirePanelPassword(ctx, existing.ID); err != nil {
			return User{}, err
		}
		if err := store.linkIdentity(ctx, identity.Provider, identity.Subject, existing.ID, now); err != nil {
			return User{}, err
		}
		s.syncExternalProfile(ctx, existing.ID, identity)
		return existing, nil
	} else if !errors.Is(err, ErrUnauthorized) {
		return User{}, err
	}
	if !policy.AutoCreate {
		return User{}, ErrSSONotProvisioned
	}
	if !mapped {
		return User{}, ErrSSONoRole
	}
	password, err := randomPassword()
	if err != nil {
		return User{}, err
	}
	created, err := s.CreateUser(ctx, identity.Username, password, role)
	if errors.Is(err, ErrUserExists) {
		return User{}, ErrSSOConflict
	}
	if err != nil {
		return User{}, err
	}
	if err := store.linkIdentity(ctx, identity.Provider, identity.Subject, created.ID, now); err != nil {
		// No half-made account that nobody can sign in to.
		_ = s.SoftDeleteUser(ctx, created.ID)
		return User{}, err
	}
	s.syncExternalProfile(ctx, created.ID, identity)
	user, err := s.store.User(ctx, created.ID)
	if err != nil {
		return User{}, err
	}
	return user, nil
}

// retirePanelPassword replaces an account's panel password with a random
// one nobody knows.
func (s *Service) retirePanelPassword(ctx context.Context, userID string) error {
	password, err := randomPassword()
	if err != nil {
		return err
	}
	if accounts, err := s.accounts(); err == nil {
		return accounts.setPasswordChecked(ctx, userID, password, false)
	}
	return s.SetPassword(ctx, userID, password)
}

// syncExternalProfile copies the name and address the provider gave. A
// value the panel would refuse (an address another account uses, say) is
// skipped: it never blocks the sign-in.
func (s *Service) syncExternalProfile(ctx context.Context, userID string, identity ExternalIdentity) {
	accounts, err := s.accounts()
	if err != nil {
		return
	}
	var update UserProfileUpdate
	name := []rune(strings.TrimSpace(identity.DisplayName))
	if len(name) > 64 {
		name = name[:64]
	}
	if value := string(name); value != "" {
		if cleaned, err := cleanProfileField(&value, 64, false); err == nil {
			update.DisplayName = cleaned
		}
	}
	if value := strings.TrimSpace(identity.Email); value != "" {
		if cleaned, err := cleanProfileField(&value, 254, true); err == nil {
			update.Email = cleaned
		}
	}
	if update.DisplayName == nil && update.Email == nil {
		return
	}
	if err := accounts.updateProfile(ctx, userID, update); err != nil && update.Email != nil && update.DisplayName != nil {
		update.Email = nil
		_ = accounts.updateProfile(ctx, userID, update)
	}
}

// ExternalSignIn is a sign-in a provider already vouched for.
type ExternalSignIn struct {
	Identity                 ExternalIdentity
	Policy                   ExternalPolicy
	ClientAddress, UserAgent string
}

// SignInExternal finishes a single sign-on: the address allowlist, the
// account's lock and the panel's two-factor step apply as for a password
// sign-in. Like SignIn it returns ErrMFARequired with a pending token for
// CompleteMFA.
func (s *Service) SignInExternal(ctx context.Context, input ExternalSignIn) (Session, User, string, error) {
	policy := s.Policy(ctx)
	if !policy.AddressAllowed(input.ClientAddress) {
		return Session{}, User{}, "", ErrAddressDenied
	}
	user, err := s.ResolveExternal(ctx, input.Identity, input.Policy)
	if err != nil {
		return Session{}, User{}, "", err
	}
	return s.finishPasswordlessSignIn(ctx, user, policy, input.ClientAddress, input.UserAgent)
}

// finishPasswordlessSignIn is the part of SignIn after the first factor.
func (s *Service) finishPasswordlessSignIn(ctx context.Context, user User, policy Policy, clientAddress, userAgent string) (Session, User, string, error) {
	accounts, _ := s.accounts()
	if accounts != nil {
		_, lockedUntil, found, err := accounts.loginState(ctx, user.Username)
		if err != nil {
			return Session{}, User{}, "", err
		}
		if found && lockedUntil.After(s.now()) {
			return Session{}, User{}, "", ErrLocked
		}
		flags, err := accounts.accountFlags(ctx, user.ID)
		if err != nil {
			return Session{}, User{}, "", err
		}
		if flags.MFAEnabled {
			token, err := s.newPending(pendingMFA{userID: user.ID, clientIP: clientAddress, userAgent: userAgent, expires: s.now().Add(5 * time.Minute)})
			if err != nil {
				return Session{}, User{}, "", err
			}
			return Session{}, user, token, ErrMFARequired
		}
		_ = accounts.clearLoginFailures(ctx, user.ID)
	}
	session, err := s.issueSession(ctx, user, policy, clientAddress, userAgent)
	return session, user, "", err
}

// directorySignIn is the LDAP half of SignIn. It only runs for a name with
// no local account, an account linked to the directory, or (when linking is
// on) a local non-administrator account of the same name.
func (s *Service) directorySignIn(ctx context.Context, username, password string) (User, error) {
	if s.directory == nil || !s.directory.Enabled(ctx) {
		return User{}, ErrUnauthorized
	}
	store, err := s.identities()
	if err != nil {
		return User{}, ErrUnauthorized
	}
	username = strings.TrimSpace(username)
	if username == "" || password == "" || !validUsername(username) {
		return User{}, ErrUnauthorized
	}
	if existing, err := s.store.UserByUsername(ctx, username); err == nil {
		provider, err := store.userProvider(ctx, existing.ID)
		if err != nil {
			return User{}, err
		}
		if provider != "" && provider != ProviderLDAP {
			return User{}, ErrUnauthorized
		}
		if provider == "" && (existing.Role == RoleAdmin || !s.directory.Mapping(ctx).LinkExisting) {
			// A local account keeps its panel password: the directory is not
			// asked, and a local administrator is never taken over.
			return User{}, ErrUnauthorized
		}
	} else if !errors.Is(err, ErrUnauthorized) {
		return User{}, err
	}
	identity, policy, err := s.directory.Authenticate(ctx, username, password)
	if err != nil {
		return User{}, err
	}
	identity.Provider = ProviderLDAP
	return s.ResolveExternal(ctx, identity, policy)
}

// checkDirectoryPassword confirms the password of an account linked to the
// directory: the directory must accept it and name this same account.
func (s *Service) checkDirectoryPassword(ctx context.Context, userID, username, password string) error {
	if s.directory == nil || !s.directory.Enabled(ctx) || password == "" {
		return ErrPasswordMismatch
	}
	store, err := s.identities()
	if err != nil {
		return err
	}
	identity, _, err := s.directory.Authenticate(ctx, username, password)
	if err != nil {
		if errors.Is(err, ErrDirectoryUnavailable) {
			return err
		}
		return ErrPasswordMismatch
	}
	owner, err := store.identityOwner(ctx, ProviderLDAP, strings.TrimSpace(identity.Subject))
	if err != nil || owner != userID {
		return ErrPasswordMismatch
	}
	return nil
}

// confirmOwner proves the person at the keyboard owns the account before
// changing its two-factor setup: the panel password for a local account,
// the directory password for a directory account, and for an SSO account
// (which has no password) a session that signed in or confirmed its owner
// within ReauthWindow.
func (s *Service) confirmOwner(ctx context.Context, userID, username, token, password string) error {
	switch s.AuthSource(ctx, userID) {
	case ProviderOIDC:
		if token != "" && s.RecentlyVerified(token) {
			if session, err := s.store.Session(ctx, tokenKey(token)); err == nil && session.UserID == userID {
				return nil
			}
		}
		return ErrPasswordMismatch
	case ProviderLDAP:
		return s.checkDirectoryPassword(ctx, userID, username, password)
	}
	if _, err := s.store.Authenticate(ctx, username, password); err != nil {
		return ErrPasswordMismatch
	}
	return nil
}

// ConfirmSSOReauth records that the session's owner just signed in again at
// the identity provider (an identity check without a password). The
// provider's identity must be the one linked to the session's account.
func (s *Service) ConfirmSSOReauth(ctx context.Context, token string, identity ExternalIdentity) (User, error) {
	store, err := s.identities()
	if err != nil {
		return User{}, err
	}
	key := tokenKey(token)
	session, err := s.store.Session(ctx, key)
	if err != nil || !session.ExpiresAt.After(s.now()) {
		return User{}, ErrUnauthorized
	}
	owner, err := store.identityOwner(ctx, identity.Provider, strings.TrimSpace(identity.Subject))
	if err != nil || owner == "" || owner != session.UserID {
		return User{}, ErrUnauthorized
	}
	user, err := s.store.User(ctx, owner)
	if err != nil || !user.Enabled {
		return User{}, ErrUnauthorized
	}
	s.markVerified(key)
	return user, nil
}

// ValidRole reports whether role is a panel role.
func ValidRole(role string) bool { return validRole(role) }
