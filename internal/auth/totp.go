package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base32"
	"encoding/binary"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// RFC 6238 time-based one-time passwords (30 s step, 6 digits, SHA-1), the
// format every authenticator app understands.

var totpEncoding = base32.StdEncoding.WithPadding(base32.NoPadding)

func newTOTPSecret() (string, error) {
	raw := make([]byte, 20)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return totpEncoding.EncodeToString(raw), nil
}

func totpCode(secret string, counter uint64) (string, error) {
	key, err := totpEncoding.DecodeString(strings.ToUpper(strings.TrimSpace(secret)))
	if err != nil {
		return "", err
	}
	message := make([]byte, 8)
	binary.BigEndian.PutUint64(message, counter)
	mac := hmac.New(sha1.New, key)
	mac.Write(message)
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 0x0f
	value := binary.BigEndian.Uint32(sum[offset:offset+4]) & 0x7fffffff
	return fmt.Sprintf("%06d", value%1000000), nil
}

// verifyTOTP accepts the current step and one step either side for clock skew.
// Sign-in and setup use claimTOTP, which also refuses a code used before.
func verifyTOTP(secret, code string, now time.Time) bool {
	_, ok := matchTOTP(secret, code, now)
	return ok
}

func totpURL(issuer, account, secret string) string {
	label := url.PathEscape(issuer + ":" + account)
	query := url.Values{"secret": {secret}, "issuer": {issuer}, "algorithm": {"SHA1"}, "digits": {"6"}, "period": {"30"}}
	return "otpauth://totp/" + label + "?" + query.Encode()
}

// matchTOTP is verifyTOTP that also returns the time step the code is for.
func matchTOTP(secret, code string, now time.Time) (uint64, bool) {
	code = strings.ReplaceAll(strings.TrimSpace(code), " ", "")
	if len(code) != 6 || secret == "" {
		return 0, false
	}
	counter := uint64(now.Unix() / 30)
	for _, delta := range []int64{0, -1, 1} {
		step := uint64(int64(counter) + delta)
		expected, err := totpCode(secret, step)
		if err == nil && hmac.Equal([]byte(expected), []byte(code)) {
			return step, true
		}
	}
	return 0, false
}

// claimTOTP accepts a code for userID once: its time step must be later
// than the last one the account used. Steps are kept in memory; they expire
// with the 90-second window, so a restart loses nothing that matters.
func (s *Service) claimTOTP(userID, secret, code string) bool {
	step, ok := matchTOTP(secret, code, s.now())
	if !ok {
		return false
	}
	s.totpMu.Lock()
	defer s.totpMu.Unlock()
	if s.totpSteps == nil {
		s.totpSteps = map[string]uint64{}
	}
	if last, seen := s.totpSteps[userID]; seen && step <= last {
		return false
	}
	s.totpSteps[userID] = step
	// Forget steps that can no longer match, so the map stays small.
	floor := s.now().Unix()/30 - 2
	for id, last := range s.totpSteps {
		if int64(last) < floor {
			delete(s.totpSteps, id)
		}
	}
	return true
}
