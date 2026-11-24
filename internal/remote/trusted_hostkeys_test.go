package remote

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"database/sql"
	"errors"
	"net"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
	_ "modernc.org/sqlite"
)

func testHostKey(t *testing.T) ssh.PublicKey {
	t.Helper()
	public, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	key, err := ssh.NewPublicKey(public)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func trustedKeyStore(t *testing.T) (*TrustedHostKeyStore, *sql.DB) {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.Exec(`CREATE TABLE hosts (id TEXT PRIMARY KEY, address TEXT NOT NULL, ssh_port INTEGER NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO hosts (id, address, ssh_port) VALUES ('host-1', '203.0.113.7', 22)`); err != nil {
		t.Fatal(err)
	}
	store, err := NewTrustedHostKeyStore(context.Background(), db)
	if err != nil {
		t.Fatal(err)
	}
	return store, db
}

func storeCallback(store *TrustedHostKeyStore) ssh.HostKeyCallback {
	return WithPinnedHostKeys(nil, func(hostname string) (ssh.PublicKey, bool, error) {
		return store.Lookup(context.Background(), hostname)
	})
}

func TestTrustedHostKeysUnknownTrustedAndChanged(t *testing.T) {
	store, _ := trustedKeyStore(t)
	callback := storeCallback(store)
	key := testHostKey(t)

	// Unknown: refused, and the error carries the presented fingerprint.
	err := callback("203.0.113.7:22", &net.TCPAddr{}, key)
	hostKeyErr, ok := AsHostKeyError(err)
	if !errors.Is(err, ErrSSHHostKey) || !ok || hostKeyErr.Reason != HostKeyUnknown || hostKeyErr.Fingerprint != ssh.FingerprintSHA256(key) || hostKeyErr.KeyType != ssh.KeyAlgoED25519 {
		t.Fatalf("unknown key: err=%v", err)
	}

	// Trusted: the confirmed key connects.
	if _, err := store.Trust(context.Background(), "host-1", "203.0.113.7", 22, key, "admin"); err != nil {
		t.Fatal(err)
	}
	if err := callback("203.0.113.7:22", &net.TCPAddr{}, key); err != nil {
		t.Fatalf("trusted key refused: %v", err)
	}
	item, found, err := store.Get(context.Background(), "host-1")
	if err != nil || !found || item.Fingerprint != ssh.FingerprintSHA256(key) || item.TrustedBy != "admin" || item.Port != 22 {
		t.Fatalf("stored key = %+v found=%v err=%v", item, found, err)
	}

	// Changed: another key on the same host fails closed, even with a base
	// callback that would accept anything.
	other := testHostKey(t)
	acceptAll := WithPinnedHostKeys(func(string, net.Addr, ssh.PublicKey) error { return nil }, func(hostname string) (ssh.PublicKey, bool, error) {
		return store.Lookup(context.Background(), hostname)
	})
	for _, check := range []ssh.HostKeyCallback{callback, acceptAll} {
		err = check("203.0.113.7:22", &net.TCPAddr{}, other)
		hostKeyErr, ok = AsHostKeyError(err)
		if !errors.Is(err, ErrSSHHostKey) || !ok || hostKeyErr.Reason != HostKeyChanged || hostKeyErr.Fingerprint != ssh.FingerprintSHA256(other) {
			t.Fatalf("changed key: err=%v", err)
		}
	}
	if want := "host key changed"; !strings.Contains(err.Error(), want) {
		t.Fatalf("error %q does not say %q", err, want)
	}

	// Trusting the new key replaces the old one.
	if _, err := store.Trust(context.Background(), "host-1", "203.0.113.7", 22, other, "admin"); err != nil {
		t.Fatal(err)
	}
	if err := callback("203.0.113.7:22", &net.TCPAddr{}, other); err != nil {
		t.Fatalf("re-trusted key refused: %v", err)
	}

	// Reset: unknown again.
	if removed, err := store.Reset(context.Background(), "host-1"); err != nil || !removed {
		t.Fatalf("reset removed=%v err=%v", removed, err)
	}
	if hostKeyErr, ok := AsHostKeyError(callback("203.0.113.7:22", &net.TCPAddr{}, other)); !ok || hostKeyErr.Reason != HostKeyUnknown {
		t.Fatalf("after reset: %+v", hostKeyErr)
	}
}

func TestTrustedHostKeyFollowsTheHostsAddressAndPort(t *testing.T) {
	store, db := trustedKeyStore(t)
	callback := storeCallback(store)
	key := testHostKey(t)
	if _, err := store.Trust(context.Background(), "host-1", "203.0.113.7", 22, key, "admin"); err != nil {
		t.Fatal(err)
	}
	// Another port on the same address is a different endpoint.
	if hostKeyErr, ok := AsHostKeyError(callback("203.0.113.7:2222", &net.TCPAddr{}, key)); !ok || hostKeyErr.Reason != HostKeyUnknown {
		t.Fatalf("other port: %+v", hostKeyErr)
	}
	// Moving the host to another address leaves the old key behind.
	if _, err := db.Exec(`UPDATE hosts SET address = '203.0.113.8' WHERE id = 'host-1'`); err != nil {
		t.Fatal(err)
	}
	if hostKeyErr, ok := AsHostKeyError(callback("203.0.113.7:22", &net.TCPAddr{}, key)); !ok || hostKeyErr.Reason != HostKeyUnknown {
		t.Fatalf("stale address: %+v", hostKeyErr)
	}
	// A deleted host's key no longer applies.
	if _, err := db.Exec(`UPDATE hosts SET address = '203.0.113.7' WHERE id = 'host-1'`); err != nil {
		t.Fatal(err)
	}
	if err := callback("203.0.113.7:22", &net.TCPAddr{}, key); err != nil {
		t.Fatalf("restored address: %v", err)
	}
	if _, err := db.Exec(`DELETE FROM hosts WHERE id = 'host-1'`); err != nil {
		t.Fatal(err)
	}
	if hostKeyErr, ok := AsHostKeyError(callback("203.0.113.7:22", &net.TCPAddr{}, key)); !ok || hostKeyErr.Reason != HostKeyUnknown {
		t.Fatalf("deleted host: %+v", hostKeyErr)
	}
}

func TestPinnedHostKeysLookupErrorFailsClosed(t *testing.T) {
	callback := WithPinnedHostKeys(func(string, net.Addr, ssh.PublicKey) error { return nil }, func(string) (ssh.PublicKey, bool, error) {
		return nil, false, errors.New("database down")
	})
	hostKeyErr, ok := AsHostKeyError(callback("203.0.113.7:22", &net.TCPAddr{}, testHostKey(t)))
	if !ok || hostKeyErr.Reason != HostKeyLookup {
		t.Fatalf("lookup error: %+v", hostKeyErr)
	}
}

func TestScanHostKeyReadsTheServerKeyWithoutCredentials(t *testing.T) {
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(private)
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	authAttempted := make(chan bool, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		config := &ssh.ServerConfig{PasswordCallback: func(ssh.ConnMetadata, []byte) (*ssh.Permissions, error) {
			authAttempted <- true
			return nil, errors.New("no")
		}}
		config.AddHostKey(signer)
		_, _, _, _ = ssh.NewServerConn(conn, config)
	}()
	address := listener.Addr().(*net.TCPAddr)
	key, err := ScanHostKey(context.Background(), "127.0.0.1", address.Port, 0)
	if err != nil {
		t.Fatal(err)
	}
	if ssh.FingerprintSHA256(key) != ssh.FingerprintSHA256(signer.PublicKey()) {
		t.Fatalf("scanned %s, server has %s", ssh.FingerprintSHA256(key), ssh.FingerprintSHA256(signer.PublicKey()))
	}
	select {
	case <-authAttempted:
		t.Fatal("scan sent a password")
	default:
	}
}


func TestSSHConnectReportsTheRefusedKeysFingerprint(t *testing.T) {
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(private)
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		config := &ssh.ServerConfig{NoClientAuth: true}
		config.AddHostKey(signer)
		_, _, _, _ = ssh.NewServerConn(conn, config)
	}()
	port := listener.Addr().(*net.TCPAddr).Port
	err = NewSSHClient(SSHClientOptions{}).Test(context.Background(), "127.0.0.1", port, "root", "fixture", "", WithPinnedHostKeys(nil))
	hostKeyErr, ok := AsHostKeyError(err)
	if !errors.Is(err, ErrSSHHostKey) || !ok || hostKeyErr.Reason != HostKeyUnknown || hostKeyErr.Fingerprint != ssh.FingerprintSHA256(signer.PublicKey()) {
		t.Fatalf("connect err=%v", err)
	}
}
