package license

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

type memoryKV struct{ values map[string]string }

func (m *memoryKV) GetJSON(_ context.Context, key string, target any) (bool, error) {
	value, ok := m.values[key]
	if !ok {
		return false, nil
	}
	return true, json.Unmarshal([]byte(value), target)
}

func (m *memoryKV) SetJSON(_ context.Context, key string, value any) error {
	raw, err := json.Marshal(value)
	m.values[key] = string(raw)
	return err
}

func testKey(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return public, private
}

func sample(now time.Time) Signed {
	return Signed{Version: 1, ID: "L-1", Licensee: "Example Ltd", Edition: "professional", IssuedAt: now.Add(-time.Hour), ExpiresAt: now.Add(30 * 24 * time.Hour), Note: "test"}
}

func TestSignedLicenceRoundTrip(t *testing.T) {
	public, private := testKey(t)
	now := time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)
	text, err := Sign(sample(now), private)
	if err != nil {
		t.Fatal(err)
	}
	// Line breaks and spaces from email or copying do not matter.
	wrapped := text[:20] + "\n  " + text[20:40] + "\r\n" + text[40:]
	content, err := Parse(wrapped, []ed25519.PublicKey{public})
	if err != nil || content.Licensee != "Example Ltd" || content.Edition != "professional" {
		t.Fatal(content, err)
	}
	other, _ := testKey(t)
	if _, err := Parse(text, []ed25519.PublicKey{other}); !errors.Is(err, ErrSignature) {
		t.Fatalf("another key verified it: %v", err)
	}
	// Changing the content breaks the signature.
	body, signature := text[:strings.LastIndex(text, ".")], text[strings.LastIndex(text, ".")+1:]
	payload, _ := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(body, filePrefix))
	forged := strings.Replace(string(payload), "Example Ltd", "Someone Else", 1)
	if _, err := Parse(filePrefix+base64.RawURLEncoding.EncodeToString([]byte(forged))+"."+signature, []ed25519.PublicKey{public}); !errors.Is(err, ErrSignature) {
		t.Fatalf("forged licence accepted: %v", err)
	}
	for _, bad := range []string{"", "hello", "SPL1.", "SPL1.abc", "SPL1.abc.def", strings.Repeat("A", MaxFileSize+1)} {
		if _, err := Parse(bad, []ed25519.PublicKey{public}); !errors.Is(err, ErrFormat) {
			t.Fatalf("%q: %v", bad, err)
		}
	}
	incomplete := sample(now)
	incomplete.Edition = "gold"
	if _, err := Sign(incomplete, private); !errors.Is(err, ErrFormat) {
		t.Fatalf("unknown edition signed: %v", err)
	}
}

func TestBuiltInKeyIsValid(t *testing.T) {
	if len(TrustedKeys()) != len(trustedKeys) || len(trustedKeys) == 0 {
		t.Fatal("a built-in licence key is not a valid Ed25519 public key")
	}
}

func TestLicenceFiles(t *testing.T) {
	public, private := testKey(t)
	now := time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)
	files := &Files{Store: &memoryKV{values: map[string]string{}}, Keys: []ed25519.PublicKey{public}, Now: func() time.Time { return now }}
	ctx := context.Background()
	status, err := files.Status(ctx)
	if err != nil || status.Edition != FreeEdition || status.Licensed || status.Installed {
		t.Fatal(status, err)
	}
	if err := files.Capacity(ctx, 500, 500); err != nil {
		t.Fatal("the free edition has no limits:", err)
	}
	limited := sample(now)
	limited.MaxHosts = 3
	text, _ := Sign(limited, private)
	status, err = files.Install(ctx, text)
	if err != nil || !status.Licensed || status.Licensee != "Example Ltd" || status.DaysLeft == nil || *status.DaysLeft != 30 {
		t.Fatal(status, err)
	}
	if err := files.Capacity(ctx, 3, 99); err != nil {
		t.Fatal(err)
	}
	if err := files.Capacity(ctx, 4, 1); !errors.Is(err, ErrLimit) {
		t.Fatalf("over the host limit: %v", err)
	}
	// Past the expiry the panel is the free edition again, with no limits.
	now = now.Add(31 * 24 * time.Hour)
	status, _ = files.Status(ctx)
	if status.Licensed || !status.Expired || status.Edition != FreeEdition || !status.Installed {
		t.Fatalf("%+v", status)
	}
	if err := files.Capacity(ctx, 400, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := files.Install(ctx, text); err == nil || !strings.Contains(err.Error(), "expired") {
		t.Fatalf("expired licence installed: %v", err)
	}
	// A saved licence whose key is no longer trusted is reported.
	files.Keys = []ed25519.PublicKey{}
	status, _ = files.Status(ctx)
	if status.Licensed || status.Problem == "" {
		t.Fatalf("%+v", status)
	}
	if err := files.Remove(ctx); err != nil {
		t.Fatal(err)
	}
	if status, _ = files.Status(ctx); status.Installed {
		t.Fatalf("%+v", status)
	}
	// A licence that does not expire.
	files.Keys = []ed25519.PublicKey{public}
	forever := sample(now)
	forever.ExpiresAt = time.Time{}
	text, _ = Sign(forever, private)
	if status, err = files.Install(ctx, text); err != nil || status.ExpiresAt != nil || status.DaysLeft != nil || !status.Licensed {
		t.Fatal(status, err)
	}
}
