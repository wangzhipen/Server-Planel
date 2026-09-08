package credentials

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"io"
	"testing"

	_ "modernc.org/sqlite"
)

func TestCredentialResolverDecryptsServerSideWithoutPublicSecret(t *testing.T) {
	key := base64.StdEncoding.EncodeToString(make([]byte, 32))
	repository := NewMemoryRepository()
	resolver, err := NewResolver(repository, key)
	if err != nil {
		t.Fatalf("new resolver: %v", err)
	}
	public, err := resolver.Store("credential-1", "root", "secret-password", "")
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	if public.HasPassword != true || public.Username != "root" {
		t.Fatalf("public metadata = %#v", public)
	}
	secret, err := resolver.Resolve("credential-1")
	if err != nil || secret.Password != "secret-password" {
		t.Fatalf("resolve = %#v, %v", secret, err)
	}
	if got := public.String(); got == "secret-password" {
		t.Fatal("public credential must never render a secret")
	}
}

func TestCredentialResolverPublicListsMetadataOnlyAndSortsByID(t *testing.T) {
	key := base64.StdEncoding.EncodeToString(make([]byte, 32))
	resolver, err := NewResolver(NewMemoryRepository(), key)
	if err != nil {
		t.Fatalf("new resolver: %v", err)
	}
	if _, err = resolver.Store("credential-z", "deploy", "", "private-key"); err != nil {
		t.Fatalf("store z: %v", err)
	}
	if _, err = resolver.Store("credential-a", "database", "password", ""); err != nil {
		t.Fatalf("store a: %v", err)
	}
	items, err := resolver.Public()
	if err != nil {
		t.Fatalf("public: %v", err)
	}
	if len(items) != 2 || items[0].ID != "credential-a" || items[1].ID != "credential-z" {
		t.Fatalf("public order = %#v", items)
	}
	if !items[0].HasPassword || items[0].HasPrivateKey || items[1].HasPassword || !items[1].HasPrivateKey {
		t.Fatalf("public flags = %#v", items)
	}
	encoded := items[0].String() + items[1].String()
	if encoded == "passwordprivate-key" || encoded == "secret-password" {
		t.Fatal("public listing must not expose credential values")
	}
}

func TestSQLiteRepositoryResolvesMigratedV3CredentialEnvelope(t *testing.T) {
	keyBytes := make([]byte, 32)
	for index := range keyBytes {
		keyBytes[index] = byte(index + 1)
	}
	key := base64.StdEncoding.EncodeToString(keyBytes)
	database, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if _, err = database.Exec(`CREATE TABLE credentials (id TEXT PRIMARY KEY, name TEXT NOT NULL, type TEXT NOT NULL, username TEXT NOT NULL, encrypted_password TEXT, encrypted_private_key TEXT, encryption_version INTEGER NOT NULL, created_at TEXT NOT NULL, updated_at TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	legacy, err := encryptV3Envelope(keyBytes, "legacy-password")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = database.Exec(`INSERT INTO credentials VALUES (?, ?, ?, ?, ?, NULL, ?, ?, ?)`, "credential-v3", "root SSH", "ssh-password", "root", legacy, 1, "2026-01-01T00:00:00Z", "2026-01-01T00:00:00Z"); err != nil {
		t.Fatal(err)
	}
	resolver, err := NewResolver(NewSQLiteRepository(database), key)
	if err != nil {
		t.Fatal(err)
	}
	secret, err := resolver.Resolve("credential-v3")
	if err != nil || secret.Password != "legacy-password" || secret.PrivateKey != "" {
		t.Fatalf("resolve migrated V3 credential = %#v, %v", secret, err)
	}
}

func encryptV3Envelope(key []byte, value string) (string, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	iv := make([]byte, aead.NonceSize())
	if _, err = io.ReadFull(rand.Reader, iv); err != nil {
		return "", err
	}
	payload := aead.Seal(nil, iv, []byte(value), nil)
	envelope := v3Envelope{Version: 1, Algorithm: "aes-256-gcm", IV: base64.StdEncoding.EncodeToString(iv), Ciphertext: base64.StdEncoding.EncodeToString(payload[:len(payload)-aead.Overhead()]), Tag: base64.StdEncoding.EncodeToString(payload[len(payload)-aead.Overhead():])}
	encoded, err := json.Marshal(envelope)
	return string(encoded), err
}
