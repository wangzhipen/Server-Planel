package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/mail"
	"sort"
	"strings"
	"time"
)

// Roles. "member" (operator) works on the hosts granted to it, "user" does
// too but never beyond "operate", "readonly" can only look.
const (
	RoleAdmin    = "admin"
	RoleMember   = "member"
	RoleReadOnly = "readonly"
	// RoleAuditor (审计员) reads audit records, logs, recordings and reports
	// on every host and changes nothing (LA5).
	RoleAuditor = "auditor"
)

func validRole(role string) bool {
	return role == RoleAdmin || role == RoleMember || role == RoleUser || role == RoleReadOnly || role == RoleAuditor
}

// Profile is the self-service view of an account.
type Profile struct {
	ID                 string `json:"id"`
	Username           string `json:"username"`
	Role               string `json:"role"`
	DisplayName        string `json:"displayName"`
	Email              string `json:"email"`
	MFAEnabled         bool   `json:"mfaEnabled"`
	MustChangePassword bool   `json:"mustChangePassword"`
	MFASetupRequired   bool   `json:"mfaSetupRequired"`
	PasswordChangedAt  string `json:"passwordChangedAt,omitempty"`
	PasswordExpiresAt  string `json:"passwordExpiresAt,omitempty"`
	LastLoginAt        string `json:"lastLoginAt,omitempty"`
	// CreatedAt is when the account was made (the guide greets new ones).
	CreatedAt string `json:"createdAt,omitempty"`
	// AuthSource is "oidc" or "ldap" for an account that signs in through
	// single sign-on or the directory (no panel password), empty if local.
	AuthSource string `json:"authSource,omitempty"`
}

// SessionInfo describes one sign-in session without exposing its token.
type SessionInfo struct {
	ID         string `json:"id"`
	ClientIP   string `json:"clientIp"`
	UserAgent  string `json:"userAgent"`
	CreatedAt  string `json:"createdAt"`
	LastSeenAt string `json:"lastSeenAt,omitempty"`
	ExpiresAt  string `json:"expiresAt"`
	Current    bool   `json:"current"`
}

// LoginEvent is one sign-in or sign-out record from the audit log.
type LoginEvent struct {
	At       string `json:"at"`
	Action   string `json:"action"`
	Outcome  string `json:"outcome"`
	ClientIP string `json:"clientIp,omitempty"`
	Message  string `json:"message,omitempty"`
}

// UserProfileUpdate carries optional admin edits; nil means unchanged.
type UserProfileUpdate struct {
	DisplayName, Email, Note *string
	// ExpiresAt makes a temporary account: RFC 3339, or empty to clear.
	// Only administrators set it, and never on an administrator.
	ExpiresAt          *string
	MustChangePassword *bool
}

type accountFlags struct {
	MustChangePassword bool
	PasswordChangedAt  time.Time
	MFAEnabled         bool
	SealedTOTP         string
	LastLoginAt        time.Time
	CreatedAt          time.Time
	DisplayName, Email string
	Username, Role     string
}

type sessionRow struct {
	TokenHash, ClientIP, UserAgent string
	CreatedAt, ExpiresAt, LastSeen time.Time
}

// accountStore is the optional durable extension used by the account,
// lockout, MFA and session features. Stores without it fail closed.
type accountStore interface {
	loginState(ctx context.Context, username string) (id string, lockedUntil time.Time, found bool, err error)
	recordLoginFailure(ctx context.Context, id string, max int, lock time.Duration) (bool, error)
	clearLoginFailures(ctx context.Context, id string) error
	accountFlags(ctx context.Context, id string) (accountFlags, error)
	setMustChangePassword(ctx context.Context, id string, value bool) error
	setPasswordChecked(ctx context.Context, id, password string, mustChange bool) error
	updateProfile(ctx context.Context, id string, update UserProfileUpdate) error
	expireUsers(ctx context.Context) ([]string, error)
	setTOTP(ctx context.Context, id, sealed string, enabled bool) error
	createSessionWithMeta(ctx context.Context, session Session, clientIP, userAgent string) error
	listSessions(ctx context.Context, userID string) ([]sessionRow, error)
	deleteSessions(ctx context.Context, userID string, tokenHashes []string, all bool, keep string) (int, error)
	touchSession(ctx context.Context, tokenHash string, at, expiresAt time.Time) error
	unlock(ctx context.Context, id string) error
	loginHistory(ctx context.Context, id, username string, limit int) ([]LoginEvent, error)
	userGroups(ctx context.Context, id string) ([]string, error)
	setUserGroups(ctx context.Context, id string, groupIDs []string) error
}

type pendingMFA struct {
	userID, clientIP, userAgent string
	expires                     time.Time
	attempts                    int
}

// SecretBox seals the TOTP secret at rest (the credential encryption key).
type SecretBox struct {
	Seal func(string) (string, error)
	Open func(string) (string, error)
}

var secretBox SecretBox

// SetSecretBox installs the at-rest sealing for MFA secrets.
func SetSecretBox(box SecretBox) { secretBox = box }

func seal(value string) (string, error) {
	if secretBox.Seal == nil {
		return "plain:" + value, nil
	}
	sealed, err := secretBox.Seal(value)
	if err != nil {
		return "", err
	}
	return "sealed:" + sealed, nil
}

func unseal(value string) (string, error) {
	switch {
	case value == "":
		return "", nil
	case strings.HasPrefix(value, "plain:"):
		return strings.TrimPrefix(value, "plain:"), nil
	case strings.HasPrefix(value, "sealed:"):
		if secretBox.Open == nil {
			return "", errors.New("MFA secret key is unavailable")
		}
		return secretBox.Open(strings.TrimPrefix(value, "sealed:"))
	}
	return "", errors.New("unknown MFA secret format")
}

// requireUser reports ErrUserNotFound for an account that does not exist (or
// was deleted), so writes about it are refused instead of silently changing
// nothing or failing on a foreign key. Stores that cannot tell are let through.
func (s *Service) requireUser(ctx context.Context, userID string) error {
	accounts, err := s.accounts()
	if err != nil {
		return nil
	}
	if _, err := accounts.accountFlags(ctx, userID); errors.Is(err, sql.ErrNoRows) {
		return ErrUserNotFound
	}
	return nil
}

func (s *Service) accounts() (accountStore, error) {
	if s == nil {
		return nil, ErrUnavailable
	}
	store, ok := s.store.(accountStore)
	if !ok {
		return nil, ErrUnavailable
	}
	return store, nil
}

// SessionID derives the public identifier of a session from its stored hash.
func SessionID(tokenHash string) string {
	sum := sha256.Sum256([]byte("session-id:" + tokenHash))
	return hex.EncodeToString(sum[:8])
}

// TokenSessionID returns the public session id for a raw cookie token.
func TokenSessionID(token string) string { return SessionID(tokenKey(token)) }

// LoginInput is one sign-in attempt.
type LoginInput struct {
	Username, Password, ClientAddress, UserAgent string
}

// SignIn applies the address allowlist, lockout and MFA policy around the
// password check. When MFA is enabled it returns ErrMFARequired together with
// a short-lived pending token for CompleteMFA.
func (s *Service) SignIn(ctx context.Context, input LoginInput) (Session, User, string, error) {
	policy := s.Policy(ctx)
	if !policy.AddressAllowed(input.ClientAddress) {
		return Session{}, User{}, "", ErrAddressDenied
	}
	accounts, _ := s.accounts()
	lockFor := time.Duration(policy.LockoutMinutes) * time.Minute
	// Wrong passwords lock only the address that sent them (see
	// loginThrottle); the account-wide lock is kept for MFA failures, which
	// already required the right password.
	if accounts != nil && s.throttle.locked(input.Username, input.ClientAddress, s.now()) {
		return Session{}, User{}, "", ErrLocked
	}
	if accounts != nil {
		_, lockedUntil, found, err := accounts.loginState(ctx, input.Username)
		if err != nil {
			return Session{}, User{}, "", err
		}
		if found && lockedUntil.After(s.now()) {
			return Session{}, User{}, "", ErrLocked
		}
	}
	user, err := s.store.Authenticate(ctx, input.Username, input.Password)
	if err != nil && s.directory != nil {
		// A name with no local password account may be a directory user.
		user, err = s.directorySignIn(ctx, input.Username, input.Password)
		if errors.Is(err, ErrDirectoryUnavailable) {
			// An outage is not a wrong password: it counts toward no lock.
			return Session{}, User{}, "", err
		}
	}
	if err != nil {
		if errors.Is(err, ErrSSONoRole) || errors.Is(err, ErrSSONotProvisioned) || errors.Is(err, ErrSSOConflict) {
			// The directory accepted the password; the panel refuses the account.
			return Session{}, User{}, "", err
		}
		if accounts != nil && s.throttle.fail(input.Username, input.ClientAddress, policy.MaxFailedLogins, lockFor, s.now()) {
			return Session{}, User{}, "", ErrLocked
		}
		return Session{}, User{}, "", ErrUnauthorized
	}
	s.throttle.succeed(input.Username, input.ClientAddress)
	if accounts != nil {
		flags, err := accounts.accountFlags(ctx, user.ID)
		if err != nil {
			return Session{}, User{}, "", err
		}
		if flags.MFAEnabled {
			token, err := s.newPending(pendingMFA{userID: user.ID, clientIP: input.ClientAddress, userAgent: input.UserAgent, expires: s.now().Add(5 * time.Minute)})
			if err != nil {
				return Session{}, User{}, "", err
			}
			return Session{}, user, token, ErrMFARequired
		}
		_ = accounts.clearLoginFailures(ctx, user.ID)
	}
	session, err := s.issueSession(ctx, user, policy, input.ClientAddress, input.UserAgent)
	return session, user, "", err
}

// CompleteMFA finishes a sign-in that SignIn paused for a one-time code.
func (s *Service) CompleteMFA(ctx context.Context, pendingToken, code, clientAddress string) (Session, User, error) {
	accounts, err := s.accounts()
	if err != nil {
		return Session{}, User{}, err
	}
	key := tokenKey(pendingToken)
	s.pendingMu.Lock()
	item, ok := s.pending[key]
	if ok && (item.expires.Before(s.now()) || item.clientIP != clientAddress) {
		delete(s.pending, key)
		ok = false
	}
	if ok {
		delete(s.pending, key)
	} // Claim this challenge before checking the code.
	s.pendingMu.Unlock()
	if !ok {
		return Session{}, User{}, ErrUnauthorized
	}
	flags, err := accounts.accountFlags(ctx, item.userID)
	if err != nil {
		return Session{}, User{}, ErrUnauthorized
	}
	// An authenticator code or a recovery code (used up here).
	if _, ok := s.checkSecondFactor(ctx, item.userID, flags, code); !ok {
		policy := s.Policy(ctx)
		item.attempts++
		if policy.MaxFailedLogins > 0 {
			locked, failureErr := accounts.recordLoginFailure(ctx, item.userID, policy.MaxFailedLogins, time.Duration(policy.LockoutMinutes)*time.Minute)
			if failureErr != nil {
				return Session{}, User{}, failureErr
			}
			if locked {
				return Session{}, User{}, ErrLocked
			}
		}
		if item.attempts < 5 && item.expires.After(s.now()) && ctx.Err() == nil {
			s.pendingMu.Lock()
			s.pending[key] = item
			s.pendingMu.Unlock()
		}
		return Session{}, User{}, ErrInvalidCode
	}
	s.dropPending(key)
	user, err := s.store.User(ctx, item.userID)
	if err != nil || !user.Enabled {
		return Session{}, User{}, ErrUnauthorized
	}
	_ = accounts.clearLoginFailures(ctx, user.ID)
	session, err := s.issueSession(ctx, user, s.Policy(ctx), item.clientIP, item.userAgent)
	return session, user, err
}

func (s *Service) newPending(item pendingMFA) (string, error) {
	raw := make([]byte, 24)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	s.pendingMu.Lock()
	defer s.pendingMu.Unlock()
	if s.pending == nil {
		s.pending = map[string]pendingMFA{}
	}
	for key, value := range s.pending {
		if value.expires.Before(s.now()) {
			delete(s.pending, key)
		}
	}
	s.pending[tokenKey(token)] = item
	return token, nil
}

func (s *Service) dropPending(key string) {
	s.pendingMu.Lock()
	delete(s.pending, key)
	s.pendingMu.Unlock()
}

func (s *Service) issueSession(ctx context.Context, user User, policy Policy, clientIP, userAgent string) (Session, error) {
	if manager, ok := s.store.(userManager); ok {
		_ = manager.touchLogin(ctx, user.ID)
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return Session{}, err
	}
	session := Session{Token: base64.RawURLEncoding.EncodeToString(raw), UserID: user.ID, ExpiresAt: s.now().Add(policy.SessionTTL(s.ttl))}
	persisted := session
	persisted.Token = tokenKey(session.Token)
	s.markVerified(persisted.Token)
	var err error
	if accounts, accErr := s.accounts(); accErr == nil {
		if len(userAgent) > 300 {
			userAgent = userAgent[:300]
		}
		err = accounts.createSessionWithMeta(ctx, persisted, clientIP, userAgent)
		if err == nil && policy.MaxSessionsPerUser > 0 {
			if rows, listErr := accounts.listSessions(ctx, user.ID); listErr == nil && len(rows) > policy.MaxSessionsPerUser {
				excess := make([]string, 0, len(rows)-policy.MaxSessionsPerUser)
				for _, row := range rows[policy.MaxSessionsPerUser:] {
					if row.TokenHash != persisted.Token {
						excess = append(excess, row.TokenHash)
					}
				}
				if len(excess) > 0 {
					_, _ = accounts.deleteSessions(ctx, user.ID, excess, false, "")
				}
			}
		}
	} else {
		err = s.store.CreateSession(ctx, persisted)
	}
	if err != nil {
		return Session{}, err
	}
	return session, nil
}

// decorate fills the policy-derived flags of an authenticated user.
func (s *Service) decorate(ctx context.Context, user User) User {
	decorated, err := s.authenticatedUser(ctx, user)
	if err != nil {
		user.MustChangePassword = true
		return user
	}
	return decorated
}

func (s *Service) authenticatedUser(ctx context.Context, user User) (User, error) {
	accounts, err := s.accounts()
	if err != nil {
		// Memory/custom stores without account-policy support retain their
		// existing contract. A supported store failing to read is different.
		return user, nil
	}
	flags, err := accounts.accountFlags(ctx, user.ID)
	if err != nil {
		return User{}, ErrUnauthorized
	}
	policy := s.cachedPolicy(ctx)
	user.MustChangePassword = flags.MustChangePassword || passwordExpired(policy, flags.PasswordChangedAt, s.now())
	user.MFASetupRequired = policy.RequireMFAForAdmins && user.Role == RoleAdmin && !flags.MFAEnabled
	return user, nil
}

func passwordExpired(policy Policy, changed, now time.Time) bool {
	return policy.PasswordExpiryDays > 0 && !changed.IsZero() && now.After(changed.Add(time.Duration(policy.PasswordExpiryDays)*24*time.Hour))
}

func (s *Service) cachedPolicy(ctx context.Context) Policy {
	s.touchMu.Lock()
	if s.policyCache != nil && s.now().Before(s.policyCachedAt.Add(10*time.Second)) {
		policy := *s.policyCache
		s.touchMu.Unlock()
		return policy
	}
	s.touchMu.Unlock()
	policy := s.Policy(ctx)
	s.touchMu.Lock()
	s.policyCache, s.policyCachedAt = &policy, s.now()
	s.touchMu.Unlock()
	return policy
}

// InvalidatePolicy drops the cached policy after a settings change.
func (s *Service) InvalidatePolicy() {
	s.touchMu.Lock()
	s.policyCache = nil
	s.touchMu.Unlock()
}

func (s *Service) touch(ctx context.Context, token string) {
	accounts, err := s.accounts()
	if err != nil {
		return
	}
	key := tokenKey(token)
	now := s.now()
	s.touchMu.Lock()
	if s.touched == nil {
		s.touched = map[string]time.Time{}
	}
	last, seen := s.touched[key]
	if seen && now.Sub(last) < time.Minute {
		s.touchMu.Unlock()
		return
	}
	if len(s.touched) > 10000 {
		s.touched = map[string]time.Time{}
	}
	s.touched[key] = now
	s.touchMu.Unlock()
	// The session timeout is an idle timeout: activity pushes the expiry out,
	// so a working user is not signed out mid-task at a fixed wall-clock time.
	_ = accounts.touchSession(ctx, key, now, now.Add(s.Policy(ctx).SessionTTL(s.ttl)))
}

// Profile returns the caller's own account view.
func (s *Service) Profile(ctx context.Context, userID string) (Profile, error) {
	accounts, err := s.accounts()
	if err != nil {
		return Profile{}, err
	}
	flags, err := accounts.accountFlags(ctx, userID)
	if err != nil {
		return Profile{}, ErrUserNotFound
	}
	policy := s.Policy(ctx)
	profile := Profile{ID: userID, Username: flags.Username, Role: flags.Role, DisplayName: flags.DisplayName, Email: flags.Email, MFAEnabled: flags.MFAEnabled}
	profile.MustChangePassword = flags.MustChangePassword || passwordExpired(policy, flags.PasswordChangedAt, s.now())
	profile.MFASetupRequired = policy.RequireMFAForAdmins && flags.Role == RoleAdmin && !flags.MFAEnabled
	if !flags.PasswordChangedAt.IsZero() {
		profile.PasswordChangedAt = flags.PasswordChangedAt.UTC().Format(time.RFC3339)
		if policy.PasswordExpiryDays > 0 {
			profile.PasswordExpiresAt = flags.PasswordChangedAt.Add(time.Duration(policy.PasswordExpiryDays) * 24 * time.Hour).UTC().Format(time.RFC3339)
		}
	}
	if !flags.LastLoginAt.IsZero() {
		profile.LastLoginAt = flags.LastLoginAt.UTC().Format(time.RFC3339)
	}
	if !flags.CreatedAt.IsZero() {
		profile.CreatedAt = flags.CreatedAt.UTC().Format(time.RFC3339)
	}
	profile.AuthSource = s.AuthSource(ctx, userID)
	if profile.AuthSource != "" {
		// The provider owns the password; the panel never asks to change it.
		profile.MustChangePassword = false
		profile.PasswordExpiresAt = ""
	}
	return profile, nil
}

func cleanProfileField(value *string, limit int, email bool) (*string, error) {
	if value == nil {
		return nil, nil
	}
	clean := strings.TrimSpace(*value)
	if len([]rune(clean)) > limit || strings.ContainsAny(clean, "\x00\r\n") {
		return nil, fmt.Errorf("%w: field too long or contains control characters", ErrInvalidUserInput)
	}
	if email && clean != "" {
		if address, err := mail.ParseAddress(clean); err != nil || address.Address != clean {
			return nil, fmt.Errorf("%w: invalid email address", ErrInvalidUserInput)
		}
	}
	return &clean, nil
}

// UpdateProfile changes profile fields; Note is only honoured for admins.
func (s *Service) UpdateProfile(ctx context.Context, userID string, update UserProfileUpdate) error {
	accounts, err := s.accounts()
	if err != nil {
		return err
	}
	if err := s.requireUser(ctx, userID); err != nil {
		return err
	}
	if update.DisplayName, err = cleanProfileField(update.DisplayName, 64, false); err != nil {
		return err
	}
	if update.Email, err = cleanProfileField(update.Email, 254, true); err != nil {
		return err
	}
	if update.Note, err = cleanProfileField(update.Note, 500, false); err != nil {
		return err
	}
	if update.ExpiresAt != nil {
		value := strings.TrimSpace(*update.ExpiresAt)
		if value != "" {
			at, parseErr := time.Parse(time.RFC3339, value)
			if parseErr != nil {
				return fmt.Errorf("%w: expiry must be a date and time", ErrInvalidUserInput)
			}
			if !at.After(time.Now()) {
				return fmt.Errorf("%w: expiry must be in the future", ErrInvalidUserInput)
			}
			flags, flagsErr := accounts.accountFlags(ctx, userID)
			if flagsErr != nil {
				return ErrUserNotFound
			}
			if flags.Role == "admin" {
				return fmt.Errorf("%w: administrators cannot be temporary", ErrInvalidUserInput)
			}
			value = at.UTC().Format(time.RFC3339)
		}
		update.ExpiresAt = &value
	}
	return accounts.updateProfile(ctx, userID, update)
}

// ChangeOwnPassword verifies the current password, applies the policy, stores
// the new password and signs out every other session of the user.
func (s *Service) ChangeOwnPassword(ctx context.Context, userID, currentToken, current, next string) error {
	accounts, err := s.accounts()
	if err != nil {
		return err
	}
	flags, err := accounts.accountFlags(ctx, userID)
	if err != nil {
		return ErrUserNotFound
	}
	if s.AuthSource(ctx, userID) != "" {
		return ErrExternalAccount
	}
	if _, err := s.store.Authenticate(ctx, flags.Username, current); err != nil {
		return ErrPasswordMismatch
	}
	if current == next {
		return fmt.Errorf("%w: the new password must differ from the current one", ErrWeakPassword)
	}
	if err := s.Policy(ctx).CheckPassword(next); err != nil {
		return err
	}
	if err := accounts.setPasswordChecked(ctx, userID, next, false); err != nil {
		return err
	}
	_, err = accounts.deleteSessions(ctx, userID, nil, true, tokenKey(currentToken))
	if err == nil && s.OnRevokeTokens != nil {
		s.OnRevokeTokens(ctx, userID)
	}
	return err
}

// AdminSetPassword is the administrator reset: policy applies, every session
// of the user ends, and mustChange forces a new password at next sign-in.
func (s *Service) AdminSetPassword(ctx context.Context, userID, password string, mustChange bool) error {
	accounts, err := s.accounts()
	if err != nil {
		return s.SetPassword(ctx, userID, password)
	}
	if s.AuthSource(ctx, userID) != "" {
		return ErrExternalAccount
	}
	if err := s.Policy(ctx).CheckPassword(password); err != nil {
		return err
	}
	if err := accounts.setPasswordChecked(ctx, userID, password, mustChange); err != nil {
		return err
	}
	_, err = accounts.deleteSessions(ctx, userID, nil, true, "")
	if err == nil && s.OnRevokeTokens != nil {
		s.OnRevokeTokens(ctx, userID)
	}
	return err
}

// CreateUserWith creates a user honouring the password policy and profile.
func (s *Service) CreateUserWith(ctx context.Context, username, password, role string, mustChange bool, update UserProfileUpdate) (ManagedUser, error) {
	if err := s.Policy(ctx).CheckPassword(password); err != nil {
		return ManagedUser{}, err
	}
	user, err := s.CreateUser(ctx, username, password, role)
	if err != nil {
		return ManagedUser{}, err
	}
	if accounts, accErr := s.accounts(); accErr == nil {
		if mustChange {
			if err := accounts.setMustChangePassword(ctx, user.ID, true); err != nil {
				return user, err
			}
			user.MustChangePassword = true
		}
		if update.DisplayName != nil || update.Email != nil || update.Note != nil || update.ExpiresAt != nil || update.MustChangePassword != nil {
			if err := s.UpdateProfile(ctx, user.ID, update); err != nil {
				return user, err
			}
			if update.ExpiresAt != nil {
				user.ExpiresAt = strings.TrimSpace(*update.ExpiresAt)
			}
		}
	}
	return user, nil
}

// BeginMFASetup creates a new, not yet active TOTP secret for the user.
// The password is checked first: a stolen session must not be able to put its
// own authenticator on the account.
func (s *Service) BeginMFASetup(ctx context.Context, userID, password string) (string, string, error) {
	return s.BeginMFASetupForSession(ctx, userID, "", password)
}

// BeginMFASetupForSession is BeginMFASetup for a browser session: an SSO
// account, which has no password, proves itself with a recent sign-in or
// identity check of that session instead.
func (s *Service) BeginMFASetupForSession(ctx context.Context, userID, token, password string) (string, string, error) {
	accounts, err := s.accounts()
	if err != nil {
		return "", "", err
	}
	flags, err := accounts.accountFlags(ctx, userID)
	if err != nil {
		return "", "", ErrUserNotFound
	}
	if flags.MFAEnabled {
		return "", "", fmt.Errorf("%w: two-factor authentication is already enabled", ErrInvalidUserInput)
	}
	if err := s.confirmOwner(ctx, userID, flags.Username, token, password); err != nil {
		return "", "", err
	}
	secret, err := newTOTPSecret()
	if err != nil {
		return "", "", err
	}
	sealed, err := seal(secret)
	if err != nil {
		return "", "", err
	}
	if err := accounts.setTOTP(ctx, userID, sealed, false); err != nil {
		return "", "", err
	}
	return secret, totpURL("Server Panel", flags.Username, secret), nil
}

// EnableMFA activates the pending secret after the user proves one code,
// and returns the account's first set of recovery codes (shown once).
func (s *Service) EnableMFA(ctx context.Context, userID, code string) ([]string, error) {
	accounts, err := s.accounts()
	if err != nil {
		return nil, err
	}
	flags, err := accounts.accountFlags(ctx, userID)
	if err != nil {
		return nil, ErrUserNotFound
	}
	secret, err := unseal(flags.SealedTOTP)
	if err != nil || secret == "" {
		return nil, fmt.Errorf("%w: start the setup first", ErrInvalidUserInput)
	}
	if !s.claimTOTP(userID, secret, code) {
		return nil, ErrInvalidCode
	}
	// Codes first: two-factor never ends up on without a way back in.
	codes, err := s.newRecoveryCodes(ctx, userID)
	if err != nil && !errors.Is(err, ErrUnavailable) {
		return nil, err
	}
	if err := accounts.setTOTP(ctx, userID, flags.SealedTOTP, true); err != nil {
		return nil, err
	}
	return codes, nil
}

// DisableMFA turns two-factor off after re-checking the password.
func (s *Service) DisableMFA(ctx context.Context, userID, password string) error {
	return s.DisableMFAForSession(ctx, userID, "", password)
}

// DisableMFAForSession is DisableMFA for a browser session (see
// BeginMFASetupForSession).
func (s *Service) DisableMFAForSession(ctx context.Context, userID, token, password string) error {
	accounts, err := s.accounts()
	if err != nil {
		return err
	}
	flags, err := accounts.accountFlags(ctx, userID)
	if err != nil {
		return ErrUserNotFound
	}
	if err := s.confirmOwner(ctx, userID, flags.Username, token, password); err != nil {
		return err
	}
	if err := accounts.setTOTP(ctx, userID, "", false); err != nil {
		return err
	}
	// A lost device may hold passkeys too: they go with the reset.
	if err := s.clearPasskeys(ctx, userID); err != nil {
		return err
	}
	return s.clearRecoveryCodes(ctx, userID)
}

// ResetMFA is the administrator recovery for a lost authenticator.
func (s *Service) ResetMFA(ctx context.Context, userID string) error {
	accounts, err := s.accounts()
	if err != nil {
		return err
	}
	if err := accounts.setTOTP(ctx, userID, "", false); err != nil {
		return err
	}
	// A lost device may hold passkeys too: clear them along with TOTP.
	if err := s.clearPasskeys(ctx, userID); err != nil {
		return err
	}
	return s.clearRecoveryCodes(ctx, userID)
}

// Unlock clears a temporary lockout.
func (s *Service) Unlock(ctx context.Context, userID string) error {
	accounts, err := s.accounts()
	if err != nil {
		return err
	}
	return accounts.unlock(ctx, userID)
}

// Sessions lists the user's live sessions; currentToken marks the caller's.
func (s *Service) Sessions(ctx context.Context, userID, currentToken string) ([]SessionInfo, error) {
	accounts, err := s.accounts()
	if err != nil {
		return nil, err
	}
	rows, err := accounts.listSessions(ctx, userID)
	if err != nil {
		return nil, err
	}
	current := ""
	if currentToken != "" {
		current = tokenKey(currentToken)
	}
	out := make([]SessionInfo, 0, len(rows))
	for _, row := range rows {
		if !row.ExpiresAt.After(s.now()) {
			continue
		}
		info := SessionInfo{ID: SessionID(row.TokenHash), ClientIP: row.ClientIP, UserAgent: row.UserAgent, CreatedAt: row.CreatedAt.UTC().Format(time.RFC3339), ExpiresAt: row.ExpiresAt.UTC().Format(time.RFC3339), Current: row.TokenHash == current}
		if !row.LastSeen.IsZero() {
			info.LastSeenAt = row.LastSeen.UTC().Format(time.RFC3339)
		}
		out = append(out, info)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt > out[j].CreatedAt })
	return out, nil
}

// RevokeSession ends one session by public id; empty id ends all sessions of
// the user except keepToken (when given).
func (s *Service) RevokeSession(ctx context.Context, userID, sessionID, keepToken string) (int, error) {
	accounts, err := s.accounts()
	if err != nil {
		return 0, err
	}
	keep := ""
	if keepToken != "" {
		keep = tokenKey(keepToken)
	}
	if sessionID == "" {
		return accounts.deleteSessions(ctx, userID, nil, true, keep)
	}
	rows, err := accounts.listSessions(ctx, userID)
	if err != nil {
		return 0, err
	}
	for _, row := range rows {
		if SessionID(row.TokenHash) == sessionID {
			return accounts.deleteSessions(ctx, userID, []string{row.TokenHash}, false, "")
		}
	}
	return 0, ErrUserNotFound
}

// LoginHistory returns recent sign-in events for one user.
func (s *Service) LoginHistory(ctx context.Context, userID string, limit int) ([]LoginEvent, error) {
	accounts, err := s.accounts()
	if err != nil {
		return nil, err
	}
	flags, err := accounts.accountFlags(ctx, userID)
	if err != nil {
		return nil, ErrUserNotFound
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	return accounts.loginHistory(ctx, userID, flags.Username, limit)
}

// UserGroups / SetUserGroups manage host-group grants.
func (s *Service) UserGroups(ctx context.Context, userID string) ([]string, error) {
	accounts, err := s.accounts()
	if err != nil {
		return nil, err
	}
	return accounts.userGroups(ctx, userID)
}

func (s *Service) SetUserGroups(ctx context.Context, userID string, groupIDs []string) error {
	accounts, err := s.accounts()
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	clean := []string{}
	for _, id := range groupIDs {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		clean = append(clean, id)
	}
	return accounts.setUserGroups(ctx, userID, clean)
}

// BatchResult reports per-user outcomes of a bulk action.
type BatchResult struct {
	ID      string `json:"id"`
	Success bool   `json:"success"`
	Message string `json:"message,omitempty"`
}

// BatchUsers applies enable/disable/delete to many users; actorID is never
// changed so an administrator cannot lock themselves out in bulk.
func (s *Service) BatchUsers(ctx context.Context, actorID, action string, ids []string) ([]BatchResult, error) {
	if action != "enable" && action != "disable" && action != "delete" && action != "unlock" && action != "signout" {
		return nil, fmt.Errorf("%w: action must be enable, disable, delete, unlock or signout", ErrInvalidUserInput)
	}
	if len(ids) == 0 || len(ids) > 500 {
		return nil, fmt.Errorf("%w: select between 1 and 500 users", ErrInvalidUserInput)
	}
	results := make([]BatchResult, 0, len(ids))
	for _, id := range ids {
		result := BatchResult{ID: id}
		var err error
		switch {
		case id == actorID:
			err = errors.New("cannot change your own account in a batch")
		case action == "delete":
			err = s.SoftDeleteUser(ctx, id)
		case action == "disable":
			_, err = s.UpdateUser(ctx, id, "", "disabled")
		case action == "unlock":
			err = s.Unlock(ctx, id)
		case action == "signout":
			_, err = s.RevokeSession(ctx, id, "", "")
			if err == nil && s.OnRevokeTokens != nil {
				s.OnRevokeTokens(ctx, id)
			}
		default:
			_, err = s.UpdateUser(ctx, id, "", "active")
		}
		if err != nil {
			result.Message = err.Error()
		} else {
			result.Success = true
		}
		results = append(results, result)
	}
	return results, nil
}

// SignInApproved signs a user in on another device after they approved the
// request from a session they already hold (QR sign-in). The new session is
// held to the same address allowlist and account state as a password
// sign-in; the approving session already passed the password and any second
// factor.
func (s *Service) SignInApproved(ctx context.Context, userID, clientAddress, userAgent string) (Session, User, error) {
	policy := s.Policy(ctx)
	if !policy.AddressAllowed(clientAddress) {
		return Session{}, User{}, ErrAddressDenied
	}
	user, err := s.store.User(ctx, userID)
	if err != nil || !user.Enabled {
		return Session{}, User{}, ErrUnauthorized
	}
	if accounts, accErr := s.accounts(); accErr == nil {
		if _, lockedUntil, found, stateErr := accounts.loginState(ctx, user.Username); stateErr != nil {
			return Session{}, User{}, stateErr
		} else if found && lockedUntil.After(s.now()) {
			return Session{}, User{}, ErrLocked
		}
	}
	session, err := s.issueSession(ctx, user, policy, clientAddress, userAgent)
	return session, user, err
}

// ExpireTemporaryUsers disables temporary accounts past their expiry and
// ends their sessions; it returns the user names it disabled.
func (s *Service) ExpireTemporaryUsers(ctx context.Context) ([]string, error) {
	accounts, err := s.accounts()
	if err != nil {
		return nil, err
	}
	return accounts.expireUsers(ctx)
}
