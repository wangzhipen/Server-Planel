package auth

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
)

// Passkeys (account plan A7). An account may hold up to ten passkeys,
// added, named and removed in its settings. A passkey signs in on its own
// (the authenticator checks a PIN or biometric, so it stands for both
// factors) unless the security policy turns that off, and stands in for the
// authenticator code at the two-factor step. Browsers accept passkeys only
// on HTTPS (or localhost) under a domain name, never an IP address, so the
// panel offers them only there.

const (
	MaxPasskeys        = 10
	passkeyCeremonyTTL = 5 * time.Minute
	maxCeremonies      = 2000
)

var (
	// ErrPasskeyNeedsDomain: the panel is reached by IP address.
	ErrPasskeyNeedsDomain = errors.New("Passkey 需要通过域名访问面板")
	// ErrPasskeyNeedsHTTPS: the panel is reached over plain HTTP.
	ErrPasskeyNeedsHTTPS = errors.New("Passkey 需要通过 HTTPS 访问面板")
	// ErrPasskeyFailed: the browser's answer did not check out, or the
	// ceremony expired.
	ErrPasskeyFailed = errors.New("Passkey 验证失败，请重试")
	// ErrPasskeyNotFound: no such passkey on this account.
	ErrPasskeyNotFound = errors.New("找不到这个 Passkey")
	// ErrPasskeyLimit: the account holds the most passkeys it may.
	ErrPasskeyLimit = errors.New("每个账号最多 10 个 Passkey")
	// ErrPasskeyDisabled: the policy keeps passkeys to the second step.
	ErrPasskeyDisabled = errors.New("安全策略不允许只用 Passkey 登录")
)

// PasskeyRP is the relying party a request reaches: the panel's host name
// and origin.
type PasskeyRP struct {
	ID     string
	Origin string
}

// PasskeyRPFor checks a panel address ("https://panel.example.com:8443")
// and returns its relying party, or why passkeys cannot work there.
func PasskeyRPFor(baseURL string) (PasskeyRP, error) {
	parsed, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil || parsed.Host == "" {
		return PasskeyRP{}, ErrPasskeyNeedsDomain
	}
	host := strings.ToLower(parsed.Hostname())
	if net.ParseIP(host) != nil || !strings.Contains(host, ".") && host != "localhost" {
		return PasskeyRP{}, ErrPasskeyNeedsDomain
	}
	local := host == "localhost" || strings.HasSuffix(host, ".localhost")
	if parsed.Scheme != "https" && !(local && parsed.Scheme == "http") {
		return PasskeyRP{}, ErrPasskeyNeedsHTTPS
	}
	return PasskeyRP{ID: host, Origin: parsed.Scheme + "://" + strings.ToLower(parsed.Host)}, nil
}

func (rp PasskeyRP) relyingParty() (*webauthn.WebAuthn, error) {
	if rp.ID == "" || rp.Origin == "" {
		return nil, ErrPasskeyNeedsDomain
	}
	return webauthn.New(&webauthn.Config{RPDisplayName: "Server Panel", RPID: rp.ID, RPOrigins: []string{rp.Origin}})
}

// Passkey is one passkey as its owner sees it.
type Passkey struct {
	ID         string    `json:"id"`
	Name       string    `json:"name"`
	CreatedAt  time.Time `json:"createdAt"`
	LastUsedAt time.Time `json:"lastUsedAt,omitzero"`
	// Synced: the passkey can live in a password manager or cloud keychain
	// rather than on one device.
	Synced bool `json:"synced"`
}

type storedPasskey struct {
	Passkey
	Credential webauthn.Credential
}

type passkeyStore interface {
	passkeyHandle(ctx context.Context, userID string, create bool) ([]byte, error)
	passkeyOwner(ctx context.Context, handle []byte) (string, error)
	listPasskeys(ctx context.Context, userID string) ([]storedPasskey, error)
	addPasskey(ctx context.Context, userID string, passkey storedPasskey) error
	renamePasskey(ctx context.Context, userID, id, name string) (bool, error)
	deletePasskey(ctx context.Context, userID, id string) (bool, error)
	usePasskey(ctx context.Context, id string, credential webauthn.Credential, now time.Time) error
	clearPasskeys(ctx context.Context, userID string) error
}

func (s *Service) passkeyStore() (passkeyStore, error) {
	if s == nil {
		return nil, ErrUnavailable
	}
	store, ok := s.store.(passkeyStore)
	if !ok {
		return nil, ErrUnavailable
	}
	return store, nil
}

// PasskeysSupported reports whether the store keeps passkeys.
func (s *Service) PasskeysSupported() bool {
	_, err := s.passkeyStore()
	return err == nil
}

func passkeyID(credentialID []byte) string {
	return base64.RawURLEncoding.EncodeToString(credentialID)
}

// passkeyUser is an account as the WebAuthn library sees it.
type passkeyUser struct {
	id, name string
	handle   []byte
	stored   []storedPasskey
}

func (u *passkeyUser) WebAuthnID() []byte          { return u.handle }
func (u *passkeyUser) WebAuthnName() string        { return u.name }
func (u *passkeyUser) WebAuthnDisplayName() string { return u.name }
func (u *passkeyUser) WebAuthnCredentials() []webauthn.Credential {
	out := make([]webauthn.Credential, len(u.stored))
	for i, item := range u.stored {
		out[i] = item.Credential
	}
	return out
}

func (s *Service) loadPasskeyUser(ctx context.Context, store passkeyStore, userID string, create bool) (*passkeyUser, error) {
	user, err := s.store.User(ctx, userID)
	if err != nil {
		return nil, err
	}
	handle, err := store.passkeyHandle(ctx, userID, create)
	if err != nil {
		return nil, err
	}
	stored, err := store.listPasskeys(ctx, userID)
	if err != nil {
		return nil, err
	}
	return &passkeyUser{id: user.ID, name: user.Username, handle: handle, stored: stored}, nil
}

// passkeyCeremonies keeps the server half of a ceremony between its two
// requests, in memory: a ceremony lasts five minutes and is used once.
type passkeyCeremonies struct {
	mu    sync.Mutex
	items map[string]passkeyCeremony
}

type passkeyCeremony struct {
	purpose string // register | signin | mfa
	userID  string
	rpID    string
	session webauthn.SessionData
	expires time.Time
}

func (c *passkeyCeremonies) put(item passkeyCeremony, now time.Time) (string, error) {
	raw := make([]byte, 18)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	id := base64.RawURLEncoding.EncodeToString(raw)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.items == nil {
		c.items = map[string]passkeyCeremony{}
	}
	if len(c.items) >= maxCeremonies {
		for key, old := range c.items {
			if !old.expires.After(now) {
				delete(c.items, key)
			}
		}
		if len(c.items) >= maxCeremonies {
			return "", ErrPasskeyFailed
		}
	}
	c.items[id] = item
	return id, nil
}

// take claims a ceremony: it works once, before it expires, for the same
// purpose, account and relying party it began with.
func (c *passkeyCeremonies) take(id, purpose, userID, rpID string, now time.Time) (webauthn.SessionData, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	item, ok := c.items[id]
	delete(c.items, id)
	if !ok || item.purpose != purpose || item.userID != userID || item.rpID != rpID || !item.expires.After(now) {
		return webauthn.SessionData{}, false
	}
	return item.session, true
}

// ListPasskeys returns an account's passkeys, oldest first.
func (s *Service) ListPasskeys(ctx context.Context, userID string) ([]Passkey, error) {
	store, err := s.passkeyStore()
	if err != nil {
		return nil, err
	}
	stored, err := store.listPasskeys(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]Passkey, 0, len(stored))
	for _, item := range stored {
		out = append(out, item.Passkey)
	}
	return out, nil
}

// BeginPasskeyRegistration starts adding a passkey to the account: the
// options go to navigator.credentials.create, the ceremony ID comes back
// with its answer.
func (s *Service) BeginPasskeyRegistration(ctx context.Context, rp PasskeyRP, userID string) (any, string, error) {
	store, err := s.passkeyStore()
	if err != nil {
		return nil, "", err
	}
	relyingParty, err := rp.relyingParty()
	if err != nil {
		return nil, "", err
	}
	user, err := s.loadPasskeyUser(ctx, store, userID, true)
	if err != nil {
		return nil, "", err
	}
	if len(user.stored) >= MaxPasskeys {
		return nil, "", ErrPasskeyLimit
	}
	creation, session, err := relyingParty.BeginRegistration(user,
		webauthn.WithResidentKeyRequirement(protocol.ResidentKeyRequirementRequired),
		webauthn.WithAuthenticatorSelection(protocol.AuthenticatorSelection{ResidentKey: protocol.ResidentKeyRequirementRequired, RequireResidentKey: protocol.ResidentKeyRequired(), UserVerification: protocol.VerificationRequired}),
		webauthn.WithExclusions(webauthn.Credentials(user.WebAuthnCredentials()).CredentialDescriptors()),
	)
	if err != nil {
		return nil, "", err
	}
	id, err := s.passkeys.put(passkeyCeremony{purpose: "register", userID: userID, rpID: rp.ID, session: *session, expires: s.now().Add(passkeyCeremonyTTL)}, s.now())
	if err != nil {
		return nil, "", err
	}
	return creation, id, nil
}

func cleanPasskeyName(name string) (string, error) {
	name = strings.Join(strings.Fields(name), " ")
	if name == "" {
		name = "Passkey"
	}
	if utf8.RuneCountInString(name) > 64 {
		return "", fmt.Errorf("%w: a passkey name is at most 64 characters", ErrInvalidUserInput)
	}
	return name, nil
}

// FinishPasskeyRegistration checks the browser's answer and keeps the new
// passkey under the given name.
func (s *Service) FinishPasskeyRegistration(ctx context.Context, rp PasskeyRP, userID, ceremonyID, name string, response []byte) (Passkey, error) {
	store, err := s.passkeyStore()
	if err != nil {
		return Passkey{}, err
	}
	name, err = cleanPasskeyName(name)
	if err != nil {
		return Passkey{}, err
	}
	relyingParty, err := rp.relyingParty()
	if err != nil {
		return Passkey{}, err
	}
	session, ok := s.passkeys.take(ceremonyID, "register", userID, rp.ID, s.now())
	if !ok {
		return Passkey{}, ErrPasskeyFailed
	}
	user, err := s.loadPasskeyUser(ctx, store, userID, false)
	if err != nil {
		return Passkey{}, err
	}
	if len(user.stored) >= MaxPasskeys {
		return Passkey{}, ErrPasskeyLimit
	}
	parsed, err := protocol.ParseCredentialCreationResponseBytes(response)
	if err != nil {
		return Passkey{}, ErrPasskeyFailed
	}
	credential, err := relyingParty.CreateCredential(user, session, parsed)
	if err != nil {
		return Passkey{}, ErrPasskeyFailed
	}
	now := s.now().UTC()
	item := storedPasskey{Passkey: Passkey{ID: passkeyID(credential.ID), Name: name, CreatedAt: now, Synced: credential.Flags.BackupEligible}, Credential: *credential}
	if err := store.addPasskey(ctx, userID, item); err != nil {
		return Passkey{}, err
	}
	return item.Passkey, nil
}

// RenamePasskey names one of the account's passkeys.
func (s *Service) RenamePasskey(ctx context.Context, userID, id, name string) error {
	store, err := s.passkeyStore()
	if err != nil {
		return err
	}
	name, err = cleanPasskeyName(name)
	if err != nil {
		return err
	}
	found, err := store.renamePasskey(ctx, userID, id, name)
	if err != nil {
		return err
	}
	if !found {
		return ErrPasskeyNotFound
	}
	return nil
}

// DeletePasskey removes one of the account's passkeys and returns its name.
func (s *Service) DeletePasskey(ctx context.Context, userID, id string) (string, error) {
	store, err := s.passkeyStore()
	if err != nil {
		return "", err
	}
	name := ""
	if items, err := store.listPasskeys(ctx, userID); err == nil {
		for _, item := range items {
			if item.ID == id {
				name = item.Name
			}
		}
	}
	found, err := store.deletePasskey(ctx, userID, id)
	if err != nil {
		return "", err
	}
	if !found {
		return "", ErrPasskeyNotFound
	}
	return name, nil
}

func (s *Service) clearPasskeys(ctx context.Context, userID string) error {
	store, err := s.passkeyStore()
	if err != nil {
		return nil
	}
	return store.clearPasskeys(ctx, userID)
}

// pendingUser is the account a two-factor step is waiting on, without
// claiming the step.
func (s *Service) pendingUser(pendingToken, clientAddress string) (string, bool) {
	s.pendingMu.Lock()
	defer s.pendingMu.Unlock()
	item, ok := s.pending[tokenKey(pendingToken)]
	if !ok || item.expires.Before(s.now()) || item.clientIP != clientAddress {
		return "", false
	}
	return item.userID, true
}

// PendingHasPasskeys reports whether the account at a two-factor step has a
// passkey to offer instead of the code.
func (s *Service) PendingHasPasskeys(ctx context.Context, pendingToken, clientAddress string) bool {
	store, err := s.passkeyStore()
	if err != nil {
		return false
	}
	userID, ok := s.pendingUser(pendingToken, clientAddress)
	if !ok {
		return false
	}
	items, err := store.listPasskeys(ctx, userID)
	return err == nil && len(items) > 0
}

// BeginPasskeySignIn starts a sign-in with a passkey: on its own when
// pendingToken is empty (the browser offers the passkeys it holds for the
// panel), or as the second step of a password sign-in.
func (s *Service) BeginPasskeySignIn(ctx context.Context, rp PasskeyRP, pendingToken, clientAddress string) (any, string, error) {
	store, err := s.passkeyStore()
	if err != nil {
		return nil, "", err
	}
	relyingParty, err := rp.relyingParty()
	if err != nil {
		return nil, "", err
	}
	if pendingToken == "" {
		if s.Policy(ctx).PasskeySignInDisabled {
			return nil, "", ErrPasskeyDisabled
		}
		assertion, session, err := relyingParty.BeginDiscoverableLogin(webauthn.WithUserVerification(protocol.VerificationRequired))
		if err != nil {
			return nil, "", err
		}
		id, err := s.passkeys.put(passkeyCeremony{purpose: "signin", rpID: rp.ID, session: *session, expires: s.now().Add(passkeyCeremonyTTL)}, s.now())
		return assertion, id, err
	}
	userID, ok := s.pendingUser(pendingToken, clientAddress)
	if !ok {
		return nil, "", ErrUnauthorized
	}
	user, err := s.loadPasskeyUser(ctx, store, userID, false)
	if err != nil {
		return nil, "", ErrUnauthorized
	}
	if len(user.stored) == 0 {
		return nil, "", ErrPasskeyNotFound
	}
	assertion, session, err := relyingParty.BeginLogin(user, webauthn.WithUserVerification(protocol.VerificationPreferred))
	if err != nil {
		return nil, "", err
	}
	id, err := s.passkeys.put(passkeyCeremony{purpose: "mfa", userID: userID, rpID: rp.ID, session: *session, expires: s.now().Add(passkeyCeremonyTTL)}, s.now())
	return assertion, id, err
}

// checkedPasskey keeps a used passkey's counter and refuses one that looks
// copied (its signature counter went backwards).
func (s *Service) checkedPasskey(ctx context.Context, store passkeyStore, credential *webauthn.Credential) error {
	if credential == nil || credential.Authenticator.CloneWarning {
		return ErrPasskeyFailed
	}
	return store.usePasskey(ctx, passkeyID(credential.ID), *credential, s.now().UTC())
}

// FinishPasskeySignIn checks the browser's answer and starts a session. On
// its own (empty pendingToken) the passkey must have checked the person
// (PIN or biometric); as a second step it ends the pending sign-in. The
// account is held to the same address allowlist, lockout and state as a
// password sign-in.
func (s *Service) FinishPasskeySignIn(ctx context.Context, rp PasskeyRP, ceremonyID, pendingToken string, response []byte, clientAddress, userAgent string) (Session, User, error) {
	store, err := s.passkeyStore()
	if err != nil {
		return Session{}, User{}, err
	}
	relyingParty, err := rp.relyingParty()
	if err != nil {
		return Session{}, User{}, err
	}
	policy := s.Policy(ctx)
	if !policy.AddressAllowed(clientAddress) {
		return Session{}, User{}, ErrAddressDenied
	}
	parsed, parseErr := protocol.ParseCredentialRequestResponseBytes(response)
	if pendingToken == "" {
		if policy.PasskeySignInDisabled {
			return Session{}, User{}, ErrPasskeyDisabled
		}
		session, ok := s.passkeys.take(ceremonyID, "signin", "", rp.ID, s.now())
		if !ok || parseErr != nil {
			return Session{}, User{}, ErrPasskeyFailed
		}
		var owner *passkeyUser
		found, credential, err := relyingParty.ValidatePasskeyLogin(func(_, handle []byte) (webauthn.User, error) {
			userID, err := store.passkeyOwner(ctx, handle)
			if err != nil {
				return nil, err
			}
			owner, err = s.loadPasskeyUser(ctx, store, userID, false)
			if err != nil {
				return nil, err
			}
			if !bytes.Equal(owner.handle, handle) {
				return nil, ErrPasskeyFailed
			}
			return owner, nil
		}, session, parsed)
		if err != nil || found == nil || owner == nil || !credential.Flags.UserVerified {
			return Session{}, User{}, ErrPasskeyFailed
		}
		if err := s.checkedPasskey(ctx, store, credential); err != nil {
			return Session{}, User{}, err
		}
		if s.AuthSource(ctx, owner.id) != "" {
			// An SSO or directory account signs in at its provider first, so
			// switching it off there keeps it out; its passkey is the second
			// step only.
			return Session{}, User{}, ErrPasskeyFailed
		}
		return s.passkeySession(ctx, owner.id, policy, clientAddress, userAgent)
	}
	// The second step of a password sign-in: claim the pending step first,
	// like CompleteMFA, so one answer cannot be used twice.
	key := tokenKey(pendingToken)
	s.pendingMu.Lock()
	item, ok := s.pending[key]
	if ok && (item.expires.Before(s.now()) || item.clientIP != clientAddress) {
		delete(s.pending, key)
		ok = false
	}
	if ok {
		delete(s.pending, key)
	}
	s.pendingMu.Unlock()
	if !ok {
		return Session{}, User{}, ErrUnauthorized
	}
	retry := func() {
		item.attempts++
		if item.attempts < 5 && item.expires.After(s.now()) {
			s.pendingMu.Lock()
			s.pending[key] = item
			s.pendingMu.Unlock()
		}
	}
	session, ok := s.passkeys.take(ceremonyID, "mfa", item.userID, rp.ID, s.now())
	if !ok || parseErr != nil {
		retry()
		return Session{}, User{}, ErrPasskeyFailed
	}
	user, err := s.loadPasskeyUser(ctx, store, item.userID, false)
	if err != nil {
		return Session{}, User{}, ErrUnauthorized
	}
	credential, err := relyingParty.ValidateLogin(user, session, parsed)
	if err != nil {
		retry()
		return Session{}, User{}, ErrPasskeyFailed
	}
	if err := s.checkedPasskey(ctx, store, credential); err != nil {
		return Session{}, User{}, err
	}
	return s.passkeySession(ctx, item.userID, policy, item.clientIP, item.userAgent)
}

func (s *Service) passkeySession(ctx context.Context, userID string, policy Policy, clientAddress, userAgent string) (Session, User, error) {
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
		_ = accounts.clearLoginFailures(ctx, user.ID)
	}
	session, err := s.issueSession(ctx, user, policy, clientAddress, userAgent)
	return session, user, err
}
