package license

// Offline licence files (batch 4, 2026-12-15). A licence is a small JSON
// document signed with Ed25519 by the vendor's private key; the panel checks
// it against the public keys built in below, so no network is needed.
//
// The licence states who the panel is licensed to, the edition and how long
// the licence runs. It does not lock anything: without a licence, or with an
// expired one, the panel runs as the free edition with every feature and no
// host or user limit (decided 2026-12-15). MaxHosts and MaxUsers stay in the
// format for licences that want them; 0 means no limit.
//
// File format, one line (line breaks and spaces are ignored when read):
//
//	SPL1.<base64url payload JSON>.<base64url Ed25519 signature>
//
// The signature covers the text "SPL1.<base64url payload JSON>".

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
)

const (
	filePrefix = "SPL1."
	// FreeEdition is what the panel runs as without a valid licence.
	FreeEdition = "free"
	// MaxFileSize is the largest licence text accepted.
	MaxFileSize = 8 << 10
)

// Editions a licence may name.
var Editions = []string{"personal", "professional", "enterprise"}

// trustedKeys are the vendor's licence-signing public keys (base64). A new
// key is added here before licences signed with it are issued; old keys stay
// so issued licences keep working.
var trustedKeys = []string{
	"GFNqi3CpDHYGv5MlKCuh7U7f92qzA2rVHDOZi+ccJrs=", // 2026-12-15, ~/.server-panel/licence-signing.key
}

var (
	ErrFormat    = errors.New("这不是面板授权文件 / This is not a panel licence file")
	ErrSignature = errors.New("授权文件的签名不对，可能被改过或不是本面板签发的 / The licence signature does not match: it was changed or was not issued for this panel")
)

// Signed is the content of a licence file.
type Signed struct {
	Version   int       `json:"v"`
	ID        string    `json:"id"`
	Licensee  string    `json:"licensee"`
	Edition   string    `json:"edition"`
	IssuedAt  time.Time `json:"issuedAt"`
	ExpiresAt time.Time `json:"expiresAt,omitempty"` // zero: does not expire
	MaxHosts  int       `json:"maxHosts,omitempty"`  // 0: no limit
	MaxUsers  int       `json:"maxUsers,omitempty"`  // 0: no limit
	Note      string    `json:"note,omitempty"`
}

// Check says whether the content is complete.
func (s Signed) Check() error {
	switch {
	case s.Version != 1:
		return fmt.Errorf("%w (v%d)", ErrFormat, s.Version)
	case strings.TrimSpace(s.ID) == "" || strings.TrimSpace(s.Licensee) == "":
		return ErrFormat
	case !knownEdition(s.Edition):
		return fmt.Errorf("%w (edition %q)", ErrFormat, s.Edition)
	case s.IssuedAt.IsZero():
		return ErrFormat
	case !s.ExpiresAt.IsZero() && !s.ExpiresAt.After(s.IssuedAt):
		return fmt.Errorf("%w (expires before it was issued)", ErrFormat)
	case s.MaxHosts < 0 || s.MaxUsers < 0:
		return ErrFormat
	}
	return nil
}

func knownEdition(edition string) bool {
	for _, item := range Editions {
		if item == edition {
			return true
		}
	}
	return false
}

// Sign makes a licence file. It is used by cmd/licence, never by the panel.
func Sign(content Signed, key ed25519.PrivateKey) (string, error) {
	if err := content.Check(); err != nil {
		return "", err
	}
	payload, err := json.Marshal(content)
	if err != nil {
		return "", err
	}
	body := filePrefix + base64.RawURLEncoding.EncodeToString(payload)
	return body + "." + base64.RawURLEncoding.EncodeToString(ed25519.Sign(key, []byte(body))), nil
}

// Parse reads a licence file and checks its signature against keys (the
// built-in ones when keys is nil).
func Parse(text string, keys []ed25519.PublicKey) (Signed, error) {
	if len(text) > MaxFileSize {
		return Signed{}, ErrFormat
	}
	text = strings.Join(strings.Fields(text), "")
	if !strings.HasPrefix(text, filePrefix) {
		return Signed{}, ErrFormat
	}
	cut := strings.LastIndex(text, ".")
	if cut <= len(filePrefix) {
		return Signed{}, ErrFormat
	}
	body, signature := text[:cut], text[cut+1:]
	payload, err := base64.RawURLEncoding.DecodeString(body[len(filePrefix):])
	if err != nil {
		return Signed{}, ErrFormat
	}
	sig, err := base64.RawURLEncoding.DecodeString(signature)
	if err != nil || len(sig) != ed25519.SignatureSize {
		return Signed{}, ErrFormat
	}
	if keys == nil {
		keys = TrustedKeys()
	}
	verified := false
	for _, key := range keys {
		if ed25519.Verify(key, []byte(body), sig) {
			verified = true
			break
		}
	}
	if !verified {
		return Signed{}, ErrSignature
	}
	var content Signed
	decoder := json.NewDecoder(strings.NewReader(string(payload)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&content); err != nil {
		return Signed{}, ErrFormat
	}
	return content, content.Check()
}

// TrustedKeys are the built-in public keys.
func TrustedKeys() []ed25519.PublicKey {
	keys := []ed25519.PublicKey{}
	for _, encoded := range trustedKeys {
		raw, err := base64.StdEncoding.DecodeString(encoded)
		if err == nil && len(raw) == ed25519.PublicKeySize {
			keys = append(keys, ed25519.PublicKey(raw))
		}
	}
	return keys
}

// Status is what the panel shows about its licence.
type Status struct {
	Edition   string     `json:"edition"`  // free, or the licence's edition
	Licensed  bool       `json:"licensed"` // a valid, unexpired licence is installed
	Installed bool       `json:"installed"`
	Expired   bool       `json:"expired,omitempty"`
	ID        string     `json:"id,omitempty"`
	Licensee  string     `json:"licensee,omitempty"`
	IssuedAt  *time.Time `json:"issuedAt,omitempty"`
	ExpiresAt *time.Time `json:"expiresAt,omitempty"`
	DaysLeft  *int       `json:"daysLeft,omitempty"`
	MaxHosts  int        `json:"maxHosts"`
	MaxUsers  int        `json:"maxUsers"`
	Note      string     `json:"note,omitempty"`
	Problem   string     `json:"problem,omitempty"` // the saved file no longer verifies
}

// StatusOf describes a licence at a moment; a nil licence is the free
// edition.
func StatusOf(content *Signed, now time.Time) Status {
	if content == nil {
		return Status{Edition: FreeEdition}
	}
	issued := content.IssuedAt
	status := Status{Edition: content.Edition, Licensed: true, Installed: true, ID: content.ID, Licensee: content.Licensee, IssuedAt: &issued, MaxHosts: content.MaxHosts, MaxUsers: content.MaxUsers, Note: content.Note}
	if !content.ExpiresAt.IsZero() {
		expires := content.ExpiresAt
		status.ExpiresAt = &expires
		days := int(math.Ceil(expires.Sub(now).Hours() / 24))
		if !now.Before(expires) {
			days = 0
			status.Expired, status.Licensed, status.Edition = true, false, FreeEdition
			status.MaxHosts, status.MaxUsers = 0, 0
		}
		status.DaysLeft = &days
	}
	return status
}

// KV is where the licence file is kept (the settings table).
type KV interface {
	GetJSON(ctx context.Context, key string, target any) (bool, error)
	SetJSON(ctx context.Context, key string, value any) error
}

const fileKey = "license.file"

// Files keeps the installed licence file and answers what it allows.
type Files struct {
	Store KV
	Keys  []ed25519.PublicKey // nil: the built-in keys
	Now   func() time.Time
}

func (f *Files) now() time.Time {
	if f.Now != nil {
		return f.Now().UTC()
	}
	return time.Now().UTC()
}

// Install checks a licence file and keeps it. An expired licence is refused.
func (f *Files) Install(ctx context.Context, text string) (Status, error) {
	content, err := Parse(text, f.Keys)
	if err != nil {
		return Status{}, err
	}
	if !content.ExpiresAt.IsZero() && !f.now().Before(content.ExpiresAt) {
		return Status{}, fmt.Errorf("这个授权已于 %s 到期 / This licence expired on %s", content.ExpiresAt.Format("2006-01-02"), content.ExpiresAt.Format("2006-01-02"))
	}
	if err := f.Store.SetJSON(ctx, fileKey, strings.Join(strings.Fields(text), "")); err != nil {
		return Status{}, err
	}
	return StatusOf(&content, f.now()), nil
}

// Remove takes the licence away; the panel runs as the free edition.
func (f *Files) Remove(ctx context.Context) error {
	return f.Store.SetJSON(ctx, fileKey, "")
}

// Status reads the installed licence. A saved file that no longer verifies
// (a key was withdrawn) is reported, and the panel runs as the free edition.
func (f *Files) Status(ctx context.Context) (Status, error) {
	if f == nil || f.Store == nil {
		return StatusOf(nil, time.Now()), nil
	}
	var text string
	found, err := f.Store.GetJSON(ctx, fileKey, &text)
	if err != nil {
		return Status{}, err
	}
	if !found || strings.TrimSpace(text) == "" {
		return StatusOf(nil, f.now()), nil
	}
	content, err := Parse(text, f.Keys)
	if err != nil {
		status := StatusOf(nil, f.now())
		status.Installed, status.Problem = true, err.Error()
		return status, nil
	}
	return StatusOf(&content, f.now()), nil
}

// Capacity says whether a panel with this many hosts and users stays within
// the licence. Only a valid licence with limits can refuse; the free edition
// has none.
func (f *Files) Capacity(ctx context.Context, hosts, users int) error {
	status, err := f.Status(ctx)
	if err != nil || !status.Licensed {
		return nil
	}
	if status.MaxHosts > 0 && hosts > status.MaxHosts {
		return fmt.Errorf("%w：授权最多 %d 台主机 / the licence allows %d hosts", ErrLimit, status.MaxHosts, status.MaxHosts)
	}
	if status.MaxUsers > 0 && users > status.MaxUsers {
		return fmt.Errorf("%w：授权最多 %d 个用户 / the licence allows %d users", ErrLimit, status.MaxUsers, status.MaxUsers)
	}
	return nil
}
