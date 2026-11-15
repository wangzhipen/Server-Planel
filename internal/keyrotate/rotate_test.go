package keyrotate

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

var (
	oldKey   = base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))
	newKey   = base64.StdEncoding.EncodeToString([]byte("fedcba9876543210fedcba9876543210"))
	otherKey = base64.StdEncoding.EncodeToString([]byte("another-key-another-key-another!"))
)

func sealWith(t *testing.T, key, plain string) string {
	t.Helper()
	box, err := aead(key)
	if err != nil {
		t.Fatal(err)
	}
	nonce := make([]byte, box.NonceSize())
	nonce[0] = 7
	return base64.StdEncoding.EncodeToString(append(nonce, box.Seal(nil, nonce, []byte(plain), nil)...))
}

func openWith(t *testing.T, key, blob string) string {
	t.Helper()
	box, err := aead(key)
	if err != nil {
		t.Fatal(err)
	}
	payload, err := base64.StdEncoding.DecodeString(blob)
	if err != nil {
		t.Fatalf("not base64: %q", blob)
	}
	plain, err := box.Open(nil, payload[:box.NonceSize()], payload[box.NonceSize():], nil)
	if err != nil {
		t.Fatalf("does not open with the key: %q", blob)
	}
	return string(plain)
}

func envelopeWith(t *testing.T, key, plain string) string {
	t.Helper()
	box, _ := aead(key)
	iv := make([]byte, box.NonceSize())
	sealed := box.Seal(nil, iv, []byte(plain), nil)
	body, tag := sealed[:len(sealed)-box.Overhead()], sealed[len(sealed)-box.Overhead():]
	raw, _ := json.Marshal(envelope{Version: 1, Algorithm: "aes-256-gcm", IV: base64.StdEncoding.EncodeToString(iv), Ciphertext: base64.StdEncoding.EncodeToString(body), Tag: base64.StdEncoding.EncodeToString(tag)})
	return string(raw)
}


func TestRotateMovesEverySecretAndNothingElse(t *testing.T) {
	ctx := context.Background()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	defer db.Close()
	statements := []string{
		`CREATE TABLE credentials (id TEXT PRIMARY KEY, password TEXT, private_key TEXT, note TEXT, port INTEGER)`,
		`CREATE TABLE users (id TEXT, totp_secret TEXT)`,
		`CREATE TABLE channels (id TEXT, config TEXT)`,
		`CREATE TABLE audit_events (id TEXT, message TEXT)`,
	}
	for _, statement := range statements {
		if _, err := db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	password := sealWith(t, oldKey, "root-password")
	foreign := sealWith(t, otherKey, "not ours")
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO credentials VALUES ('c1', ?, ?, 'plain note that is long enough to look like base64 maybe', 22)`, password, envelopeWith(t, oldKey, "-----BEGIN KEY-----"))
	exec(`INSERT INTO credentials VALUES ('c2', ?, NULL, '', 22)`, foreign)
	exec(`INSERT INTO users VALUES ('u1', ?)`, "sealed:"+sealWith(t, oldKey, "JBSWY3DPEHPK3PXP"))
	exec(`INSERT INTO users VALUES ('u2', 'plain:JBSWY3DPEHPK3PXP')`)
	config := `{"url":"https://hooks.example/<x>&y","secret":"` + sealWith(t, oldKey, "hook-secret") + `","retries":3,"headers":[{"name":"X","value":"sealed:` + sealWith(t, oldKey, "token") + `"}]}`
	exec(`INSERT INTO channels VALUES ('n1', ?)`, config)
	exec(`INSERT INTO audit_events VALUES ('a1', ?)`, sealWith(t, oldKey, "skipped table"))

	resealer, err := NewResealer(oldKey, newKey)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	report, err := Rotate(ctx, tx, Dialect{}, resealer)
	if err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	for _, item := range report {
		counts[item.Table+"."+item.Name] = item.Values
	}
	if len(counts) != 4 || counts["credentials.password"] != 1 || counts["credentials.private_key"] != 1 || counts["users.totp_secret"] != 1 || counts["channels.config"] != 1 {
		t.Fatalf("report %+v", report)
	}
	var gotPassword, gotKey, gotForeign, gotNote string
	if err := db.QueryRow(`SELECT password, private_key, note FROM credentials WHERE id='c1'`).Scan(&gotPassword, &gotKey, &gotNote); err != nil {
		t.Fatal(err)
	}
	if openWith(t, newKey, gotPassword) != "root-password" || openWith(t, newKey, gotKey) != "-----BEGIN KEY-----" || !strings.HasPrefix(gotNote, "plain note") {
		t.Fatal("credentials not moved")
	}
	_ = db.QueryRow(`SELECT password FROM credentials WHERE id='c2'`).Scan(&gotForeign)
	if gotForeign != foreign {
		t.Fatal("a value sealed with another key must be left alone")
	}
	var totp, plainTOTP string
	_ = db.QueryRow(`SELECT totp_secret FROM users WHERE id='u1'`).Scan(&totp)
	_ = db.QueryRow(`SELECT totp_secret FROM users WHERE id='u2'`).Scan(&plainTOTP)
	if !strings.HasPrefix(totp, "sealed:") || openWith(t, newKey, strings.TrimPrefix(totp, "sealed:")) != "JBSWY3DPEHPK3PXP" || plainTOTP != "plain:JBSWY3DPEHPK3PXP" {
		t.Fatal("two-factor secrets")
	}
	var stored string
	_ = db.QueryRow(`SELECT config FROM channels`).Scan(&stored)
	var parsed struct {
		URL     string `json:"url"`
		Secret  string `json:"secret"`
		Retries json.Number
		Headers []struct{ Value string }
	}
	if err := json.Unmarshal([]byte(stored), &parsed); err != nil {
		t.Fatal(err)
	}
	if parsed.URL != "https://hooks.example/<x>&y" || parsed.Retries != "3" || openWith(t, newKey, parsed.Secret) != "hook-secret" || openWith(t, newKey, strings.TrimPrefix(parsed.Headers[0].Value, "sealed:")) != "token" {
		t.Fatalf("JSON leaves: %s", stored)
	}
	var audit string
	_ = db.QueryRow(`SELECT message FROM audit_events`).Scan(&audit)
	if openWith(t, oldKey, audit) != "skipped table" {
		t.Fatal("the audit table is re-signed separately, not scanned")
	}

	// A second run finds nothing left under the old key.
	tx, _ = db.BeginTx(ctx, nil)
	defer tx.Rollback()
	again, err := Rotate(ctx, tx, Dialect{}, resealer)
	if err != nil || len(again) != 0 {
		t.Fatalf("second run: %+v %v", again, err)
	}
}

func TestNewResealerChecksKeys(t *testing.T) {
	for _, pair := range [][2]string{{"", newKey}, {oldKey, "short"}, {oldKey, oldKey}} {
		if _, err := NewResealer(pair[0], pair[1]); err == nil {
			t.Fatalf("%v should be refused", pair)
		}
	}
	key, err := NewKey()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := NewResealer(oldKey, key); err != nil {
		t.Fatal(err)
	}
}
