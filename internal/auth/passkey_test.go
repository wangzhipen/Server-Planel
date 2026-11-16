package auth

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/migration"
	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/protocol/webauthncbor"
	"github.com/go-webauthn/webauthn/webauthn"
)

// passkeyFake mirrors passkey_postgres.go over the SQLite user store.
type passkeyFake struct {
	*sqliteStore
	mu      sync.Mutex
	handles map[string][]byte
	keys    map[string][]storedPasskey
}

func (f *passkeyFake) passkeyHandle(_ context.Context, userID string, create bool) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if h, ok := f.handles[userID]; ok || !create {
		return h, nil
	}
	h := make([]byte, 32)
	_, _ = rand.Read(h)
	f.handles[userID] = h
	return h, nil
}
func (f *passkeyFake) passkeyOwner(_ context.Context, handle []byte) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for id, h := range f.handles {
		if bytes.Equal(h, handle) {
			return id, nil
		}
	}
	return "", ErrPasskeyFailed
}
func (f *passkeyFake) listPasskeys(_ context.Context, userID string) ([]storedPasskey, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]storedPasskey{}, f.keys[userID]...), nil
}
func (f *passkeyFake) addPasskey(_ context.Context, userID string, item storedPasskey) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.keys[userID] = append(f.keys[userID], item)
	return nil
}
func (f *passkeyFake) renamePasskey(_ context.Context, userID, id, name string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := range f.keys[userID] {
		if f.keys[userID][i].ID == id {
			f.keys[userID][i].Name = name
			return true, nil
		}
	}
	return false, nil
}
func (f *passkeyFake) deletePasskey(_ context.Context, userID, id string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i, item := range f.keys[userID] {
		if item.ID == id {
			f.keys[userID] = append(f.keys[userID][:i], f.keys[userID][i+1:]...)
			return true, nil
		}
	}
	return false, nil
}
func (f *passkeyFake) usePasskey(_ context.Context, id string, credential webauthn.Credential, now time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, items := range f.keys {
		for i := range items {
			if items[i].ID == id {
				items[i].Credential, items[i].LastUsedAt = credential, now
			}
		}
	}
	return nil
}
func (f *passkeyFake) clearPasskeys(_ context.Context, userID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.keys, userID)
	return nil
}

// softKey is a software authenticator: one ES256 key, answering the way a
// browser would.
type softKey struct {
	id     []byte
	key    *ecdsa.PrivateKey
	handle []byte
	count  uint32
	uv     bool
}

func newSoftKey(t *testing.T) *softKey {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	id := make([]byte, 16)
	_, _ = rand.Read(id)
	return &softKey{id: id, key: key, uv: true}
}

func b64(data []byte) string { return base64.RawURLEncoding.EncodeToString(data) }

func (k *softKey) flags(extra byte) byte {
	flags := byte(0x01) | extra // user present
	if k.uv {
		flags |= 0x04
	}
	return flags
}

func clientData(kind string, challenge protocol.URLEncodedBase64, origin string) []byte {
	data, _ := json.Marshal(map[string]string{"type": kind, "challenge": b64(challenge), "origin": origin})
	return data
}

func (k *softKey) register(t *testing.T, options any, rp PasskeyRP) []byte {
	t.Helper()
	creation := options.(*protocol.CredentialCreation)
	k.handle = []byte(creation.Response.User.ID.(protocol.URLEncodedBase64))
	rpHash := sha256.Sum256([]byte(rp.ID))
	x, y := k.key.PublicKey.X.FillBytes(make([]byte, 32)), k.key.PublicKey.Y.FillBytes(make([]byte, 32))
	cose, err := webauthncbor.Marshal(map[int]any{1: 2, 3: -7, -1: 1, -2: x, -3: y})
	if err != nil {
		t.Fatal(err)
	}
	auth := append([]byte{}, rpHash[:]...)
	auth = append(auth, k.flags(0x40|0x08)) // attested data, backup eligible
	auth = binary.BigEndian.AppendUint32(auth, k.count)
	auth = append(auth, make([]byte, 16)...)
	auth = binary.BigEndian.AppendUint16(auth, uint16(len(k.id)))
	auth = append(auth, k.id...)
	auth = append(auth, cose...)
	attestation, err := webauthncbor.Marshal(map[string]any{"fmt": "none", "attStmt": map[string]any{}, "authData": auth})
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]any{"id": b64(k.id), "rawId": b64(k.id), "type": "public-key", "response": map[string]string{
		"clientDataJSON": b64(clientData("webauthn.create", creation.Response.Challenge, rp.Origin)), "attestationObject": b64(attestation)}})
	return body
}

func (k *softKey) assert(t *testing.T, options any, rp PasskeyRP) []byte {
	t.Helper()
	assertion := options.(*protocol.CredentialAssertion)
	k.count++
	rpHash := sha256.Sum256([]byte(rp.ID))
	auth := append(append([]byte{}, rpHash[:]...), k.flags(0x08))
	auth = binary.BigEndian.AppendUint32(auth, k.count)
	client := clientData("webauthn.get", assertion.Response.Challenge, rp.Origin)
	clientHash := sha256.Sum256(client)
	digest := sha256.Sum256(append(append([]byte{}, auth...), clientHash[:]...))
	signature, err := ecdsa.SignASN1(rand.Reader, k.key, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]any{"id": b64(k.id), "rawId": b64(k.id), "type": "public-key", "response": map[string]string{
		"clientDataJSON": b64(client), "authenticatorData": b64(auth), "signature": b64(signature), "userHandle": b64(k.handle)}})
	return body
}

var testRP = PasskeyRP{ID: "panel.example.com", Origin: "https://panel.example.com:8443"}

func newPasskeyService(t *testing.T) (*Service, *passkeyFake, ManagedUser) {
	t.Helper()
	migrations, err := migration.Open(filepath.Join(t.TempDir(), "passkeys.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { migrations.Close() })
	fake := &passkeyFake{sqliteStore: NewSQLiteStore(migrations.Database()).(*sqliteStore), handles: map[string][]byte{}, keys: map[string][]storedPasskey{}}
	s := NewService(fake, time.Hour)
	user, err := s.CreateUser(context.Background(), "alice", "long-enough-password", RoleMember)
	if err != nil {
		t.Fatal(err)
	}
	return s, fake, user
}

func addSoftKey(t *testing.T, s *Service, userID, name string) (*softKey, Passkey) {
	t.Helper()
	ctx := context.Background()
	options, ceremony, err := s.BeginPasskeyRegistration(ctx, testRP, userID)
	if err != nil {
		t.Fatal(err)
	}
	key := newSoftKey(t)
	passkey, err := s.FinishPasskeyRegistration(ctx, testRP, userID, ceremony, name, key.register(t, options, testRP))
	if err != nil {
		t.Fatal(err)
	}
	return key, passkey
}

func TestPasskeyRegistersAndSignsIn(t *testing.T) {
	ctx := context.Background()
	s, fake, user := newPasskeyService(t)
	key, passkey := addSoftKey(t, s, user.ID, "  Work   laptop ")
	if passkey.Name != "Work laptop" || !passkey.Synced || passkey.ID != b64(key.id) {
		t.Fatalf("passkey: %+v", passkey)
	}
	options, ceremony, err := s.BeginPasskeySignIn(ctx, testRP, "", "198.51.100.1")
	if err != nil {
		t.Fatal(err)
	}
	answer := key.assert(t, options, testRP)
	session, signedIn, err := s.FinishPasskeySignIn(ctx, testRP, ceremony, "", answer, "198.51.100.1", "test")
	if err != nil || signedIn.ID != user.ID || session.Token == "" {
		t.Fatalf("sign-in: %+v %v", signedIn, err)
	}
	if _, _, err := s.FinishPasskeySignIn(ctx, testRP, ceremony, "", answer, "198.51.100.1", "test"); !errors.Is(err, ErrPasskeyFailed) {
		t.Fatalf("a replayed answer signed in: %v", err)
	}
	if fake.keys[user.ID][0].LastUsedAt.IsZero() || fake.keys[user.ID][0].Credential.Authenticator.SignCount != 1 {
		t.Fatalf("the use was not kept: %+v", fake.keys[user.ID][0])
	}

	// A passkey that did not check the person cannot sign in on its own.
	key.uv = false
	options, ceremony, _ = s.BeginPasskeySignIn(ctx, testRP, "", "198.51.100.1")
	if _, _, err := s.FinishPasskeySignIn(ctx, testRP, ceremony, "", key.assert(t, options, testRP), "198.51.100.1", "test"); !errors.Is(err, ErrPasskeyFailed) {
		t.Fatalf("no user verification: %v", err)
	}
	key.uv = true

	// A counter that goes backwards looks like a copied key.
	key.count = 0
	options, ceremony, _ = s.BeginPasskeySignIn(ctx, testRP, "", "198.51.100.1")
	if _, _, err := s.FinishPasskeySignIn(ctx, testRP, ceremony, "", key.assert(t, options, testRP), "198.51.100.1", "test"); !errors.Is(err, ErrPasskeyFailed) {
		t.Fatalf("a cloned key signed in: %v", err)
	}
	key.count = 10

	// Another site's answer, and an unknown key, are refused.
	options, ceremony, _ = s.BeginPasskeySignIn(ctx, testRP, "", "198.51.100.1")
	if _, _, err := s.FinishPasskeySignIn(ctx, testRP, ceremony, "", key.assert(t, options, PasskeyRP{ID: "evil.example", Origin: "https://evil.example"}), "198.51.100.1", "test"); !errors.Is(err, ErrPasskeyFailed) {
		t.Fatalf("another site's answer: %v", err)
	}
	stranger := newSoftKey(t)
	stranger.handle = key.handle
	options, ceremony, _ = s.BeginPasskeySignIn(ctx, testRP, "", "198.51.100.1")
	if _, _, err := s.FinishPasskeySignIn(ctx, testRP, ceremony, "", stranger.assert(t, options, testRP), "198.51.100.1", "test"); !errors.Is(err, ErrPasskeyFailed) {
		t.Fatalf("an unknown key: %v", err)
	}

	// The policy can keep passkeys to the second step.
	policy := DefaultPolicy()
	policy.PasskeySignInDisabled = true
	s.SetPolicySource(func(context.Context) Policy { return policy })
	if _, _, err := s.BeginPasskeySignIn(ctx, testRP, "", "198.51.100.1"); !errors.Is(err, ErrPasskeyDisabled) {
		t.Fatalf("disabled by policy: %v", err)
	}
}

func TestPasskeyAsSecondStep(t *testing.T) {
	ctx := context.Background()
	s, _, user := newPasskeyService(t)
	key, _ := addSoftKey(t, s, user.ID, "")
	pending, err := s.newPending(pendingMFA{userID: user.ID, clientIP: "198.51.100.1", userAgent: "test", expires: time.Now().Add(5 * time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	if !s.PendingHasPasskeys(ctx, pending, "198.51.100.1") || s.PendingHasPasskeys(ctx, pending, "203.0.113.9") {
		t.Fatal("the step offers passkeys to the wrong address")
	}
	if _, _, err := s.BeginPasskeySignIn(ctx, testRP, pending, "203.0.113.9"); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("another address began the step: %v", err)
	}
	// A wrong answer keeps the step open for another try.
	options, ceremony, _ := s.BeginPasskeySignIn(ctx, testRP, pending, "198.51.100.1")
	wrong := newSoftKey(t)
	wrong.id, wrong.handle = key.id, key.handle
	if _, _, err := s.FinishPasskeySignIn(ctx, testRP, ceremony, pending, wrong.assert(t, options, testRP), "198.51.100.1", "test"); !errors.Is(err, ErrPasskeyFailed) {
		t.Fatalf("a wrong signature: %v", err)
	}
	options, ceremony, _ = s.BeginPasskeySignIn(ctx, testRP, pending, "198.51.100.1")
	if _, signedIn, err := s.FinishPasskeySignIn(ctx, testRP, ceremony, pending, key.assert(t, options, testRP), "198.51.100.1", "test"); err != nil || signedIn.ID != user.ID {
		t.Fatalf("second step: %v", err)
	}
	if _, _, err := s.BeginPasskeySignIn(ctx, testRP, pending, "198.51.100.1"); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("a finished step began again: %v", err)
	}
}

func TestPasskeyManagementFailures(t *testing.T) {
	ctx := context.Background()
	s, fake, user := newPasskeyService(t)
	_, passkey := addSoftKey(t, s, user.ID, "first")
	// A ceremony is used once, by its own account and site.
	options, ceremony, _ := s.BeginPasskeyRegistration(ctx, testRP, user.ID)
	key := newSoftKey(t)
	body := key.register(t, options, testRP)
	if _, err := s.FinishPasskeyRegistration(ctx, PasskeyRP{ID: "other.example", Origin: "https://other.example"}, user.ID, ceremony, "", body); !errors.Is(err, ErrPasskeyFailed) {
		t.Fatalf("another site finished the ceremony: %v", err)
	}
	options, ceremony, _ = s.BeginPasskeyRegistration(ctx, testRP, user.ID)
	if _, err := s.FinishPasskeyRegistration(ctx, testRP, "user:someone-else", ceremony, "", key.register(t, options, testRP)); !errors.Is(err, ErrPasskeyFailed) {
		t.Fatalf("another account finished the ceremony: %v", err)
	}
	options, ceremony, _ = s.BeginPasskeyRegistration(ctx, testRP, user.ID)
	if _, err := s.FinishPasskeyRegistration(ctx, testRP, user.ID, ceremony, "", []byte(`{"id":"x"}`)); !errors.Is(err, ErrPasskeyFailed) {
		t.Fatalf("a malformed answer: %v", err)
	}
	options, ceremony, _ = s.BeginPasskeyRegistration(ctx, testRP, user.ID)
	s.now = func() time.Time { return time.Now().Add(6 * time.Minute) }
	if _, err := s.FinishPasskeyRegistration(ctx, testRP, user.ID, ceremony, "", key.register(t, options, testRP)); !errors.Is(err, ErrPasskeyFailed) {
		t.Fatalf("an expired ceremony: %v", err)
	}
	s.now = time.Now
	long := string(bytes.Repeat([]byte("名"), 65))
	if err := s.RenamePasskey(ctx, user.ID, passkey.ID, long); !errors.Is(err, ErrInvalidUserInput) {
		t.Fatalf("a long name: %v", err)
	}
	if err := s.RenamePasskey(ctx, "user:someone-else", passkey.ID, "x"); !errors.Is(err, ErrPasskeyNotFound) {
		t.Fatalf("renaming another account's passkey: %v", err)
	}
	if _, err := s.DeletePasskey(ctx, "user:someone-else", passkey.ID); !errors.Is(err, ErrPasskeyNotFound) {
		t.Fatalf("deleting another account's passkey: %v", err)
	}
	if name, err := s.DeletePasskey(ctx, user.ID, passkey.ID); err != nil || name != "first" {
		t.Fatalf("delete: %q %v", name, err)
	}
	for i := 0; i < MaxPasskeys; i++ {
		fake.keys[user.ID] = append(fake.keys[user.ID], storedPasskey{Passkey: Passkey{ID: string(rune('a' + i))}})
	}
	if _, _, err := s.BeginPasskeyRegistration(ctx, testRP, user.ID); !errors.Is(err, ErrPasskeyLimit) {
		t.Fatalf("an eleventh passkey: %v", err)
	}
	if _, _, err := s.BeginPasskeyRegistration(ctx, PasskeyRP{}, user.ID); !errors.Is(err, ErrPasskeyNeedsDomain) {
		t.Fatalf("no relying party: %v", err)
	}
	plain := NewService(fake.sqliteStore, time.Hour)
	if _, err := plain.ListPasskeys(ctx, user.ID); !errors.Is(err, ErrUnavailable) || plain.PasskeysSupported() {
		t.Fatalf("a store without passkeys: %v", err)
	}
}

func TestPasskeyRPFor(t *testing.T) {
	good := map[string]PasskeyRP{
		"https://Panel.Example.com:8443/": {ID: "panel.example.com", Origin: "https://panel.example.com:8443"},
		"https://panel.example.com":       {ID: "panel.example.com", Origin: "https://panel.example.com"},
		"http://localhost:5174":           {ID: "localhost", Origin: "http://localhost:5174"},
	}
	for base, want := range good {
		if got, err := PasskeyRPFor(base); err != nil || got != want {
			t.Errorf("%s: %+v %v", base, got, err)
		}
	}
	for base, want := range map[string]error{
		"https://113.44.208.126:8443": ErrPasskeyNeedsDomain,
		"https://[2001:db8::1]":       ErrPasskeyNeedsDomain,
		"https://panel":               ErrPasskeyNeedsDomain,
		"":                            ErrPasskeyNeedsDomain,
		"http://panel.example.com":    ErrPasskeyNeedsHTTPS,
	} {
		if _, err := PasskeyRPFor(base); !errors.Is(err, want) {
			t.Errorf("%s: %v, want %v", base, err, want)
		}
	}
}
