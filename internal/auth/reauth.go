package auth

import (
	"context"
	"errors"
	"time"
)

// ReauthWindow is how long a sign-in or identity check covers sensitive
// actions (API tokens, members, security settings, deleting hosts).
const ReauthWindow = 10 * time.Minute

// reauthMaxFailures wrong answers end the session, so a stolen session
// cannot be used to guess the password.
const reauthMaxFailures = 5

// ErrReauthLimit ends a session after too many wrong identity checks.
var ErrReauthLimit = errors.New("身份确认失败次数过多，请重新登录")

type verification struct {
	at       time.Time
	failures int
}

func (s *Service) markVerified(tokenHash string) {
	s.verifiedMu.Lock()
	defer s.verifiedMu.Unlock()
	if s.verified == nil {
		s.verified = map[string]verification{}
	}
	now := s.now()
	if len(s.verified) > 10000 {
		for key, item := range s.verified {
			if now.Sub(item.at) > ReauthWindow {
				delete(s.verified, key)
			}
		}
	}
	s.verified[tokenHash] = verification{at: now}
}

// RecentlyVerified reports whether the session behind token signed in or
// confirmed its owner within ReauthWindow. Sessions from before a restart
// count as not verified; the next sensitive action asks once.
func (s *Service) RecentlyVerified(token string) bool {
	if s == nil || token == "" {
		return false
	}
	s.verifiedMu.Lock()
	defer s.verifiedMu.Unlock()
	item, ok := s.verified[tokenKey(token)]
	return ok && !item.at.IsZero() && s.now().Sub(item.at) <= ReauthWindow
}

// Reauthenticate confirms the session owner with the password and, when
// two-factor is on, a new code. Five wrong answers end the session.
func (s *Service) Reauthenticate(ctx context.Context, userID, token, password, code string) error {
	accounts, err := s.accounts()
	if err != nil {
		return err
	}
	key := tokenKey(token)
	session, err := s.store.Session(ctx, key)
	if err != nil || session.UserID != userID {
		return ErrUnauthorized
	}
	flags, err := accounts.accountFlags(ctx, userID)
	if err != nil {
		return ErrUserNotFound
	}
	failed := func(cause error) error {
		s.verifiedMu.Lock()
		if s.verified == nil {
			s.verified = map[string]verification{}
		}
		item := s.verified[key]
		item.failures++
		s.verified[key] = item
		limit := item.failures >= reauthMaxFailures
		if limit {
			delete(s.verified, key)
		}
		s.verifiedMu.Unlock()
		if limit {
			_ = s.store.DeleteSession(ctx, key)
			return ErrReauthLimit
		}
		return cause
	}
	switch s.AuthSource(ctx, userID) {
	case ProviderOIDC:
		// No password: the authenticator code alone confirms an SSO account
		// with panel two-factor; one without signs in at the provider again.
		if !flags.MFAEnabled {
			return ErrSSOReauth
		}
	case ProviderLDAP:
		if err := s.checkDirectoryPassword(ctx, userID, flags.Username, password); err != nil {
			if errors.Is(err, ErrDirectoryUnavailable) {
				return err
			}
			return failed(ErrUnauthorized)
		}
	default:
		if _, err := s.store.Authenticate(ctx, flags.Username, password); err != nil {
			return failed(ErrUnauthorized)
		}
	}
	if flags.MFAEnabled {
		if _, ok := s.checkSecondFactor(ctx, userID, flags, code); !ok {
			return failed(ErrInvalidCode)
		}
	}
	s.markVerified(key)
	return nil
}
