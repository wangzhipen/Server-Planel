package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strings"
	"sync"
	"time"
)

// Password reset by email (account plan A4). Anyone may ask for a reset
// for a username or a verified address; the answer never says whether the
// account exists. A mail goes only to a verified address of an enabled
// account, at most a few times per quarter hour. The link works once,
// within 15 minutes, and its token is stored as a hash. Two-factor still
// applies: the reset asks for an authenticator code or a recovery code.
// Afterwards every session of the account ends.

// PasswordResetTTL is how long a reset link works.
const PasswordResetTTL = 15 * time.Minute

const (
	resetPerAccount   = 3
	resetWindow       = 15 * time.Minute
	resetCodeAttempts = 5
)

// ErrResetToken: the link is unknown, used, expired or no longer allowed.
var ErrResetToken = errors.New("重置链接无效或已过期")

// ResetAccount is what the reset needs to know about an account.
type ResetAccount struct {
	ID, Username, Role string
	Email, Language    string
	Verified           bool
}

// PasswordResetMail is a reset link to send.
type PasswordResetMail struct {
	UserID, Username, To, Language, Token string
}

// ResetInfo describes a live link for the reset page.
type ResetInfo struct {
	Username  string
	NeedsCode bool
}

// ResetDone is a finished reset, for the notice mail and the audit.
type ResetDone struct {
	UserID, Username, To, Language string
	UsedRecoveryCode               bool
}

// resetStore is the durable part; stores without it fail closed.
type resetStore interface {
	findResetAccount(ctx context.Context, login string) (ResetAccount, bool, error)
	setResetToken(ctx context.Context, id, hash string, expires time.Time) error
	resetTokenOwner(ctx context.Context, hash string, now time.Time) (string, error)
	consumeResetToken(ctx context.Context, id, hash string, now time.Time) (bool, error)
}

// resetGuard keeps the per-account request count and the wrong-code count
// per link in memory; a restart only resets the counting.
type resetGuard struct {
	mu       sync.Mutex
	requests map[string][]time.Time
	failures map[string]int
}

func (s *Service) resets() (resetStore, error) {
	if s == nil {
		return nil, ErrUnavailable
	}
	store, ok := s.store.(resetStore)
	if !ok {
		return nil, ErrUnavailable
	}
	return store, nil
}

func resetTokenHash(token string) string {
	sum := sha256.Sum256([]byte("password-reset:" + token))
	return hex.EncodeToString(sum[:])
}

func (g *resetGuard) allowRequest(id string, now time.Time) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.requests == nil {
		g.requests = map[string][]time.Time{}
	}
	for key, times := range g.requests {
		if len(times) > 0 && now.Sub(times[len(times)-1]) >= resetWindow {
			delete(g.requests, key)
		}
	}
	kept := g.requests[id][:0]
	for _, at := range g.requests[id] {
		if now.Sub(at) < resetWindow {
			kept = append(kept, at)
		}
	}
	if len(kept) >= resetPerAccount {
		g.requests[id] = kept
		return false
	}
	g.requests[id] = append(kept, now)
	return true
}

// failed counts a wrong second factor for a link and reports whether the
// link has had too many.
func (g *resetGuard) failed(hash string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.failures == nil {
		g.failures = map[string]int{}
	}
	g.failures[hash]++
	if g.failures[hash] >= resetCodeAttempts {
		delete(g.failures, hash)
		return true
	}
	return false
}

func (g *resetGuard) forget(hash string) {
	g.mu.Lock()
	delete(g.failures, hash)
	g.mu.Unlock()
}

// resetAllowed applies the policy: administrators may be kept to the
// command-line recovery.
func (s *Service) resetAllowed(ctx context.Context, role string) bool {
	return !(role == RoleAdmin && s.Policy(ctx).AdminEmailResetDisabled)
}

// RequestPasswordReset looks up a username or verified address and, when
// a mail should go out, returns it with a fresh link (replacing an earlier
// one). ok is false, with no error, for every case the asker must not be
// able to tell apart: no such account, disabled, no verified address,
// administrators excluded by the policy, or too many requests.
func (s *Service) RequestPasswordReset(ctx context.Context, login string) (PasswordResetMail, bool, error) {
	store, err := s.resets()
	if err != nil {
		return PasswordResetMail{}, false, err
	}
	login = strings.TrimSpace(login)
	if login == "" || len(login) > 254 {
		return PasswordResetMail{}, false, nil
	}
	account, found, err := store.findResetAccount(ctx, login)
	if err != nil || !found {
		return PasswordResetMail{}, false, err
	}
	if !account.Verified || account.Email == "" || !s.resetAllowed(ctx, account.Role) {
		return PasswordResetMail{}, false, nil
	}
	if user, err := s.store.User(ctx, account.ID); err != nil || !user.Enabled {
		return PasswordResetMail{}, false, nil
	}
	if s.AuthSource(ctx, account.ID) != "" {
		// Its password lives with the provider; a panel one would be a
		// second way in that outlives the provider account.
		return PasswordResetMail{}, false, nil
	}
	if !s.resetGuard.allowRequest(account.ID, s.now()) {
		return PasswordResetMail{}, false, nil
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return PasswordResetMail{}, false, err
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	if err := store.setResetToken(ctx, account.ID, resetTokenHash(token), s.now().Add(PasswordResetTTL)); err != nil {
		return PasswordResetMail{}, false, err
	}
	return PasswordResetMail{UserID: account.ID, Username: account.Username, To: account.Email, Language: mailLanguage(account.Language), Token: token}, true, nil
}

func cleanResetToken(token string) (string, bool) {
	token = strings.TrimSpace(token)
	return token, token != "" && len(token) <= 128
}

// PasswordResetInfo checks a link without using it, for the reset page.
func (s *Service) PasswordResetInfo(ctx context.Context, token string) (ResetInfo, error) {
	store, err := s.resets()
	if err != nil {
		return ResetInfo{}, err
	}
	token, ok := cleanResetToken(token)
	if !ok {
		return ResetInfo{}, ErrResetToken
	}
	id, err := store.resetTokenOwner(ctx, resetTokenHash(token), s.now())
	if err != nil {
		return ResetInfo{}, err
	}
	accounts, err := s.accounts()
	if err != nil {
		return ResetInfo{}, err
	}
	flags, err := accounts.accountFlags(ctx, id)
	if err != nil || !s.resetAllowed(ctx, flags.Role) {
		return ResetInfo{}, ErrResetToken
	}
	return ResetInfo{Username: flags.Username, NeedsCode: flags.MFAEnabled}, nil
}

// ResetPassword sets a new password through a link. The password policy
// applies and, with two-factor on, an authenticator or recovery code is
// needed; five wrong codes end the link. The link is used up only by a
// reset that goes through, and then every session of the account ends.
func (s *Service) ResetPassword(ctx context.Context, token, password, code string) (ResetDone, error) {
	store, err := s.resets()
	if err != nil {
		return ResetDone{}, err
	}
	accounts, err := s.accounts()
	if err != nil {
		return ResetDone{}, err
	}
	token, ok := cleanResetToken(token)
	if !ok {
		return ResetDone{}, ErrResetToken
	}
	hash := resetTokenHash(token)
	id, err := store.resetTokenOwner(ctx, hash, s.now())
	if err != nil {
		return ResetDone{}, err
	}
	flags, err := accounts.accountFlags(ctx, id)
	if err != nil || !s.resetAllowed(ctx, flags.Role) {
		return ResetDone{}, ErrResetToken
	}
	if user, err := s.store.User(ctx, id); err != nil || !user.Enabled {
		return ResetDone{}, ErrResetToken
	}
	if err := s.Policy(ctx).CheckPassword(password); err != nil {
		return ResetDone{}, err
	}
	usedRecovery := false
	if flags.MFAEnabled {
		recovery, ok := s.checkSecondFactor(ctx, id, flags, code)
		if !ok {
			if s.resetGuard.failed(hash) {
				_, _ = store.consumeResetToken(ctx, id, hash, s.now())
				return ResetDone{}, ErrResetToken
			}
			return ResetDone{}, ErrInvalidCode
		}
		usedRecovery = recovery
	}
	used, err := store.consumeResetToken(ctx, id, hash, s.now())
	if err != nil {
		return ResetDone{}, err
	}
	if !used {
		return ResetDone{}, ErrResetToken
	}
	s.resetGuard.forget(hash)
	if err := accounts.setPasswordChecked(ctx, id, password, false); err != nil {
		return ResetDone{}, err
	}
	if _, err := accounts.deleteSessions(ctx, id, nil, true, ""); err != nil {
		return ResetDone{}, err
	}
	_ = accounts.clearLoginFailures(ctx, id)
	done := ResetDone{UserID: id, Username: flags.Username, UsedRecoveryCode: usedRecovery}
	if email, language, ok := s.VerifiedEmail(ctx, id); ok {
		done.To, done.Language = email, language
	}
	return done, nil
}
