package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
)

// Two-factor recovery codes (account plan A6). Turning two-factor on makes
// ten one-time codes, shown once and stored only as hashes. Each one stands
// in for an authenticator code once: at sign-in, for an identity check and
// for a password reset. Making a new set voids the old one; turning
// two-factor off or an administrator reset removes them.

// RecoveryCodeCount is how many codes a set has.
const RecoveryCodeCount = 10

// RecoveryCodesLow is the count at which the panel asks for a new set.
const RecoveryCodesLow = 3

// recoveryAlphabet leaves out look-alikes (0/o, 1/l/i).
const recoveryAlphabet = "abcdefghjkmnpqrstuvwxyz23456789"

const recoveryLength = 10

// recoveryStore is the durable part; stores without it fail closed.
type recoveryStore interface {
	replaceRecoveryCodes(ctx context.Context, id string, hashes []string) error
	consumeRecoveryCode(ctx context.Context, id, hash string) (bool, error)
	recoveryCodesLeft(ctx context.Context, id string) (int, error)
}

func (s *Service) recoveries() (recoveryStore, error) {
	if s == nil {
		return nil, ErrUnavailable
	}
	store, ok := s.store.(recoveryStore)
	if !ok {
		return nil, ErrUnavailable
	}
	return store, nil
}

// normalRecoveryCode lowercases a typed code and drops spaces and dashes;
// it returns "" when the result cannot be a recovery code.
func normalRecoveryCode(code string) string {
	clean := strings.Map(func(r rune) rune {
		switch r {
		case ' ', '-', '\t':
			return -1
		}
		return r
	}, strings.ToLower(strings.TrimSpace(code)))
	if len(clean) != recoveryLength {
		return ""
	}
	for _, r := range clean {
		if !strings.ContainsRune(recoveryAlphabet, r) {
			return ""
		}
	}
	return clean
}

// IsRecoveryCode reports whether a typed second factor is shaped like a
// recovery code rather than a six-digit authenticator code.
func IsRecoveryCode(code string) bool { return normalRecoveryCode(code) != "" }

func recoveryHash(userID, normal string) string {
	sum := sha256.Sum256([]byte("recovery:" + userID + ":" + normal))
	return hex.EncodeToString(sum[:])
}

func newRecoveryCode() (string, error) {
	raw := make([]byte, recoveryLength)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	out := make([]byte, recoveryLength)
	for i, b := range raw {
		// 256 is not a multiple of 31; the slight bias costs a fraction
		// of a bit on a 49-bit code.
		out[i] = recoveryAlphabet[int(b)%len(recoveryAlphabet)]
	}
	return string(out[:5]) + "-" + string(out[5:]), nil
}

// newRecoveryCodes stores a fresh set for userID and returns it for display.
func (s *Service) newRecoveryCodes(ctx context.Context, userID string) ([]string, error) {
	store, err := s.recoveries()
	if err != nil {
		return nil, err
	}
	codes := make([]string, 0, RecoveryCodeCount)
	hashes := make([]string, 0, RecoveryCodeCount)
	seen := map[string]bool{}
	for len(codes) < RecoveryCodeCount {
		code, err := newRecoveryCode()
		if err != nil {
			return nil, err
		}
		hash := recoveryHash(userID, normalRecoveryCode(code))
		if seen[hash] {
			continue
		}
		seen[hash] = true
		codes = append(codes, code)
		hashes = append(hashes, hash)
	}
	if err := store.replaceRecoveryCodes(ctx, userID, hashes); err != nil {
		return nil, err
	}
	return codes, nil
}

// RegenerateRecoveryCodes replaces the account's codes with a new set. It
// needs two-factor to be on; the old codes stop working at once.
func (s *Service) RegenerateRecoveryCodes(ctx context.Context, userID string) ([]string, error) {
	accounts, err := s.accounts()
	if err != nil {
		return nil, err
	}
	flags, err := accounts.accountFlags(ctx, userID)
	if err != nil {
		return nil, ErrUserNotFound
	}
	if !flags.MFAEnabled {
		return nil, fmt.Errorf("%w: turn on two-factor authentication first", ErrInvalidUserInput)
	}
	return s.newRecoveryCodes(ctx, userID)
}

// RecoveryCodesLeft is how many unused codes the account has.
func (s *Service) RecoveryCodesLeft(ctx context.Context, userID string) (int, error) {
	store, err := s.recoveries()
	if err != nil {
		return 0, err
	}
	return store.recoveryCodesLeft(ctx, userID)
}

func (s *Service) clearRecoveryCodes(ctx context.Context, userID string) error {
	store, err := s.recoveries()
	if errors.Is(err, ErrUnavailable) {
		return nil
	}
	if err != nil {
		return err
	}
	return store.replaceRecoveryCodes(ctx, userID, nil)
}

// checkSecondFactor accepts an authenticator code (once per time step) or
// an unused recovery code, which it uses up. It reports which one it was.
func (s *Service) checkSecondFactor(ctx context.Context, userID string, flags accountFlags, code string) (recovery bool, ok bool) {
	if normal := normalRecoveryCode(code); normal != "" {
		store, err := s.recoveries()
		if err != nil {
			return true, false
		}
		used, err := store.consumeRecoveryCode(ctx, userID, recoveryHash(userID, normal))
		return true, err == nil && used
	}
	secret, err := unseal(flags.SealedTOTP)
	if err != nil {
		return false, false
	}
	return false, s.claimTOTP(userID, secret, code)
}
