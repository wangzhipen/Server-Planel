package auth

import (
	"context"
	"errors"
	"fmt"
	"net"
	"regexp"
	"strings"
	"time"
	"unicode"
)

var (
	// ErrLocked is returned while an account is temporarily locked after too
	// many failed sign-ins.
	ErrLocked = errors.New("account temporarily locked")
	// ErrMFARequired means the password was correct and a one-time code is
	// still needed; the caller continues with CompleteMFA.
	ErrMFARequired = errors.New("one-time code required")
	// ErrAddressDenied is returned when the client address is outside the
	// configured sign-in allowlist.
	ErrAddressDenied = errors.New("sign-in not allowed from this address")
	// ErrWeakPassword wraps a password policy violation with its reason.
	ErrWeakPassword = errors.New("password does not meet the policy")
	// ErrPasswordMismatch is returned when the current password is wrong
	// during a self-service change.
	ErrPasswordMismatch = errors.New("current password is incorrect")
	// ErrInvalidCode is returned for a wrong or expired one-time code.
	ErrInvalidCode = errors.New("invalid one-time code")
)

// Policy is the panel-wide sign-in and password policy. Zero values disable
// the corresponding control; DefaultPolicy keeps the historical behaviour
// (8 characters, 2 hour sessions) plus a conservative lockout.
type Policy struct {
	PasswordMinLength     int      `json:"passwordMinLength"`
	PasswordRequireMixed  bool     `json:"passwordRequireMixed"`
	PasswordExpiryDays    int      `json:"passwordExpiryDays"`
	MaxFailedLogins       int      `json:"maxFailedLogins"`
	LockoutMinutes        int      `json:"lockoutMinutes"`
	SessionTimeoutMinutes int      `json:"sessionTimeoutMinutes"`
	MaxSessionsPerUser    int      `json:"maxSessionsPerUser"`
	AllowedNetworks       []string `json:"allowedNetworks"`
	RequireMFAForAdmins   bool     `json:"requireMfaForAdmins"`
	// AdminEmailResetDisabled keeps administrators to the command-line
	// recovery: no reset links by email for them (account plan A4).
	AdminEmailResetDisabled bool `json:"adminEmailResetDisabled"`
	// PasskeySignInDisabled keeps passkeys to the second step after a
	// password: no sign-in with a passkey alone (account plan A7).
	PasskeySignInDisabled bool `json:"passkeySignInDisabled"`
	// EntrancePath, when set, hides the sign-in page: it answers 404 until the
	// browser has opened this path once ("/ops-7f3k2").
	EntrancePath string `json:"entrancePath,omitempty"`
}

func DefaultPolicy() Policy {
	return Policy{PasswordMinLength: 8, MaxFailedLogins: 5, LockoutMinutes: 15, SessionTimeoutMinutes: 120, AllowedNetworks: []string{}}
}

// Normalize clamps values into their supported ranges.
func (p Policy) Normalize() Policy {
	clamp := func(value, low, high int) int {
		if value < low {
			return low
		}
		if value > high {
			return high
		}
		return value
	}
	defaults := DefaultPolicy()
	if p.SessionTimeoutMinutes == 0 {
		p.SessionTimeoutMinutes = defaults.SessionTimeoutMinutes
	}
	if p.LockoutMinutes == 0 {
		p.LockoutMinutes = defaults.LockoutMinutes
	}
	p.PasswordMinLength = clamp(p.PasswordMinLength, 8, 128)
	p.PasswordExpiryDays = clamp(p.PasswordExpiryDays, 0, 3650)
	p.MaxFailedLogins = clamp(p.MaxFailedLogins, 0, 100)
	p.LockoutMinutes = clamp(p.LockoutMinutes, 1, 1440)
	p.SessionTimeoutMinutes = clamp(p.SessionTimeoutMinutes, 5, 43200)
	p.MaxSessionsPerUser = clamp(p.MaxSessionsPerUser, 0, 100)
	clean := []string{}
	for _, item := range p.AllowedNetworks {
		if item = strings.TrimSpace(item); item != "" {
			clean = append(clean, item)
		}
	}
	p.AllowedNetworks = clean
	p.EntrancePath = strings.TrimSpace(p.EntrancePath)
	return p
}

// ValidateNetworks reports the first entry that is neither an IP nor a CIDR.
func ValidateNetworks(items []string) error {
	for _, item := range items {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		if net.ParseIP(item) != nil {
			continue
		}
		if _, _, err := net.ParseCIDR(item); err != nil {
			return fmt.Errorf("%w: %q is not an IP address or CIDR", ErrInvalidUserInput, item)
		}
	}
	return nil
}

// entranceShape is a secure entrance path: one segment of 6 to 64 letters,
// digits, "-" or "_".
var entranceShape = regexp.MustCompile(`^/[A-Za-z0-9_-]{6,64}$`)

// reservedEntrances are paths the panel itself serves.
var reservedEntrances = []string{"/api", "/agent", "/login", "/logout", "/static", "/app", "/desktop", "/health", "/ready", "/metrics", "/ws", "/status", "/share", "/hooks"}

// ValidateEntrance checks a secure entrance path; empty turns it off.
func ValidateEntrance(path string) error {
	path = strings.TrimSpace(path)
	if path == "" {
		return nil
	}
	if !entranceShape.MatchString(path) {
		return fmt.Errorf("secure entrance %q must be \"/\" and 6 to 64 letters, digits, \"-\" or \"_\"", path)
	}
	lower := strings.ToLower(path)
	for _, reserved := range reservedEntrances {
		if lower == reserved || strings.HasPrefix(lower, reserved+"-") || strings.HasPrefix(lower, reserved+"_") {
			return fmt.Errorf("secure entrance %q is a path the panel already uses", path)
		}
	}
	return nil
}

// AddressAllowed reports whether ip may sign in. An empty allowlist allows
// every address; loopback is always allowed so the host can recover access.
func (p Policy) AddressAllowed(address string) bool {
	if len(p.AllowedNetworks) == 0 {
		return true
	}
	ip := net.ParseIP(strings.TrimSpace(address))
	if ip == nil {
		return false
	}
	if ip.IsLoopback() {
		return true
	}
	for _, item := range p.AllowedNetworks {
		if single := net.ParseIP(item); single != nil {
			if single.Equal(ip) {
				return true
			}
			continue
		}
		if _, network, err := net.ParseCIDR(item); err == nil && network.Contains(ip) {
			return true
		}
	}
	return false
}

// CheckPassword validates a new password against the policy.
func (p Policy) CheckPassword(password string) error {
	minimum := p.PasswordMinLength
	if minimum < 8 {
		minimum = 8
	}
	if len([]rune(password)) < minimum {
		return fmt.Errorf("%w: at least %d characters", ErrWeakPassword, minimum)
	}
	if len(password) > 256 {
		return fmt.Errorf("%w: at most 256 characters", ErrWeakPassword)
	}
	if p.PasswordRequireMixed {
		var letter, digit bool
		for _, r := range password {
			letter = letter || unicode.IsLetter(r)
			digit = digit || unicode.IsDigit(r)
		}
		if !letter || !digit {
			return fmt.Errorf("%w: must contain both letters and digits", ErrWeakPassword)
		}
	}
	return nil
}

// SessionTTL is the absolute lifetime of a new session.
func (p Policy) SessionTTL(fallback time.Duration) time.Duration {
	if p.SessionTimeoutMinutes > 0 {
		return time.Duration(p.SessionTimeoutMinutes) * time.Minute
	}
	return fallback
}

// PolicySource supplies the current policy; it is read on every sign-in so a
// saved setting takes effect immediately.
type PolicySource func(context.Context) Policy

// SetPolicySource installs the policy provider; nil restores the default.
func (s *Service) SetPolicySource(source PolicySource) { s.policySource = source }

// Policy returns the effective, normalized policy.
func (s *Service) Policy(ctx context.Context) Policy {
	if s == nil || s.policySource == nil {
		return DefaultPolicy()
	}
	return s.policySource(ctx).Normalize()
}
