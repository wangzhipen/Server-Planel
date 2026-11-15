package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Email verification (account plan A2). A new address takes effect only
// after its owner opens a link sent to it: 24 hours, once, the token stored
// as a hash. Until then the account keeps its old address. Only a verified
// address is used for password recovery and security notices.

// EmailVerifyTTL is how long a verification link works.
const EmailVerifyTTL = 24 * time.Hour

var (
	// ErrEmailToken: the link is unknown, used or expired.
	ErrEmailToken = errors.New("验证链接无效或已过期")
	// ErrEmailTaken: another account already verified this address.
	ErrEmailTaken = errors.New("这个邮箱已被其他账号使用")
	// ErrEmailUnchanged: the address is already the account's verified one.
	ErrEmailUnchanged = errors.New("这个邮箱已经验证过了")
)

// EmailState is an account's address, whether it is verified, and a change
// waiting for its link.
type EmailState struct {
	Email          string
	VerifiedAt     time.Time
	Pending        string
	PendingExpires time.Time
	Language       string
}

// EmailChange is a confirmed change, for the notice to the old address.
type EmailChange struct {
	UserID, Username   string
	OldEmail, NewEmail string
	OldVerified        bool
	Language           string
}

// emailStore is the durable part; stores without it fail closed.
type emailStore interface {
	emailState(ctx context.Context, id string) (EmailState, error)
	emailTaken(ctx context.Context, email, exceptID string) (bool, error)
	setPendingEmail(ctx context.Context, id, email, tokenHash string, expires time.Time) error
	clearPendingEmail(ctx context.Context, id string) error
	confirmEmail(ctx context.Context, tokenHash string, now time.Time) (EmailChange, error)
	setMailLanguage(ctx context.Context, id, language string) error
}

func (s *Service) emails() (emailStore, error) {
	if s == nil {
		return nil, ErrUnavailable
	}
	store, ok := s.store.(emailStore)
	if !ok {
		return nil, ErrUnavailable
	}
	return store, nil
}

func emailTokenHash(token string) string {
	sum := sha256.Sum256([]byte("email-verify:" + token))
	return hex.EncodeToString(sum[:])
}

func mailLanguage(value string) string {
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(value)), "en") {
		return "en"
	}
	return "zh"
}

// EmailState returns the caller's address state.
func (s *Service) EmailState(ctx context.Context, userID string) (EmailState, error) {
	store, err := s.emails()
	if err != nil {
		return EmailState{}, err
	}
	return store.emailState(ctx, userID)
}

// RequestEmailChange records a pending address and returns the raw token
// for the link (sent to that address; never stored). Asking again replaces
// the earlier request and its link. Asking for the current address while it
// is still unverified sends a fresh link for it.
func (s *Service) RequestEmailChange(ctx context.Context, userID, email, language string) (string, error) {
	store, err := s.emails()
	if err != nil {
		return "", err
	}
	clean, err := cleanProfileField(&email, 254, true)
	if err != nil {
		return "", err
	}
	if *clean == "" {
		return "", fmt.Errorf("%w: email address required", ErrInvalidUserInput)
	}
	state, err := store.emailState(ctx, userID)
	if err != nil {
		return "", ErrUserNotFound
	}
	if strings.EqualFold(state.Email, *clean) && !state.VerifiedAt.IsZero() {
		return "", ErrEmailUnchanged
	}
	taken, err := store.emailTaken(ctx, *clean, userID)
	if err != nil {
		return "", err
	}
	if taken {
		return "", ErrEmailTaken
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	if err := store.setPendingEmail(ctx, userID, *clean, emailTokenHash(token), s.now().Add(EmailVerifyTTL)); err != nil {
		return "", err
	}
	_ = store.setMailLanguage(ctx, userID, mailLanguage(language))
	return token, nil
}

// CancelEmailChange drops a pending address; its link stops working.
func (s *Service) CancelEmailChange(ctx context.Context, userID string) error {
	store, err := s.emails()
	if err != nil {
		return err
	}
	return store.clearPendingEmail(ctx, userID)
}

// ConfirmEmail applies the pending address of the link's owner. The link
// works once and only before it expires; an address another account
// verified in the meantime is refused.
func (s *Service) ConfirmEmail(ctx context.Context, token string) (EmailChange, error) {
	store, err := s.emails()
	if err != nil {
		return EmailChange{}, err
	}
	token = strings.TrimSpace(token)
	if token == "" || len(token) > 128 {
		return EmailChange{}, ErrEmailToken
	}
	return store.confirmEmail(ctx, emailTokenHash(token), s.now())
}

// SetMailLanguage remembers the interface language mail should use.
func (s *Service) SetMailLanguage(ctx context.Context, userID, language string) error {
	store, err := s.emails()
	if err != nil {
		return err
	}
	return store.setMailLanguage(ctx, userID, mailLanguage(language))
}

// VerifiedEmail returns the account's address when it is verified, with the
// language its mail should use. Password recovery and security notices go
// only to such an address.
func (s *Service) VerifiedEmail(ctx context.Context, userID string) (string, string, bool) {
	store, err := s.emails()
	if err != nil {
		return "", "", false
	}
	state, err := store.emailState(ctx, userID)
	if err != nil || state.Email == "" || state.VerifiedAt.IsZero() {
		return "", "", false
	}
	return state.Email, mailLanguage(state.Language), true
}
