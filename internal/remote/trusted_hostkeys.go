package remote

import (
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
)

// TrustedHostKey is a host key an admin confirmed for one Direct SSH host.
type TrustedHostKey struct {
	HostID      string `json:"hostId"`
	Address     string `json:"address"`
	Port        int    `json:"port"`
	KeyType     string `json:"keyType"`
	Fingerprint string `json:"fingerprint"`
	TrustedBy   string `json:"trustedBy"`
	TrustedAt   string `json:"trustedAt"`
	key         ssh.PublicKey
}

// TrustedHostKeyStore keeps confirmed host keys in the panel database, one
// per host. A key applies only while the host still points at the address
// and SSH port it was confirmed for; editing either asks for a new
// confirmation.
type TrustedHostKeyStore struct {
	db  *sql.DB
	now func() time.Time
}

func NewTrustedHostKeyStore(ctx context.Context, db *sql.DB) (*TrustedHostKeyStore, error) {
	if db == nil {
		return nil, errors.New("trusted host keys need a database")
	}
	if _, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS ssh_trusted_host_keys (host_id TEXT PRIMARY KEY, address TEXT NOT NULL, port INTEGER NOT NULL, key_type TEXT NOT NULL, public_key TEXT NOT NULL, fingerprint TEXT NOT NULL, trusted_by TEXT NOT NULL, trusted_at TEXT NOT NULL)`); err != nil {
		return nil, err
	}
	if _, err := db.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS ssh_trusted_host_keys_endpoint ON ssh_trusted_host_keys (address, port)`); err != nil {
		return nil, err
	}
	return &TrustedHostKeyStore{db: db, now: time.Now}, nil
}

// Lookup is a WithPinnedHostKeys source for "address:port". Only keys whose
// host still has that address and port count.
func (s *TrustedHostKeyStore) Lookup(ctx context.Context, hostname string) (ssh.PublicKey, bool, error) {
	if s == nil {
		return nil, false, nil
	}
	address, port, ok := splitHostname(hostname)
	if !ok {
		return nil, false, nil
	}
	var encoded string
	err := s.db.QueryRowContext(ctx, `SELECT k.public_key FROM ssh_trusted_host_keys k JOIN hosts h ON h.id = k.host_id WHERE k.address = $1 AND k.port = $2 AND h.address = k.address AND h.ssh_port = k.port ORDER BY k.trusted_at DESC LIMIT 1`, address, port).Scan(&encoded)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	key, err := decodeHostKey(encoded)
	if err != nil {
		return nil, false, err
	}
	return key, true, nil
}

// Get returns the key trusted for hostID, if any.
func (s *TrustedHostKeyStore) Get(ctx context.Context, hostID string) (TrustedHostKey, bool, error) {
	var item TrustedHostKey
	var encoded string
	err := s.db.QueryRowContext(ctx, `SELECT host_id, address, port, key_type, public_key, fingerprint, trusted_by, trusted_at FROM ssh_trusted_host_keys WHERE host_id = $1`, hostID).Scan(&item.HostID, &item.Address, &item.Port, &item.KeyType, &encoded, &item.Fingerprint, &item.TrustedBy, &item.TrustedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return TrustedHostKey{}, false, nil
	}
	if err != nil {
		return TrustedHostKey{}, false, err
	}
	key, err := decodeHostKey(encoded)
	if err != nil {
		return TrustedHostKey{}, false, err
	}
	item.key = key
	return item, true, nil
}

// Trust records key as the trusted key of hostID at address:port.
func (s *TrustedHostKeyStore) Trust(ctx context.Context, hostID, address string, port int, key ssh.PublicKey, by string) (TrustedHostKey, error) {
	if key == nil || strings.TrimSpace(hostID) == "" || strings.TrimSpace(address) == "" || port < 1 || port > 65535 {
		return TrustedHostKey{}, errors.New("invalid trusted host key")
	}
	item := TrustedHostKey{HostID: hostID, Address: strings.TrimSpace(address), Port: port, KeyType: key.Type(), Fingerprint: ssh.FingerprintSHA256(key), TrustedBy: by, TrustedAt: s.now().UTC().Format(time.RFC3339Nano), key: key}
	_, err := s.db.ExecContext(ctx, `INSERT INTO ssh_trusted_host_keys (host_id, address, port, key_type, public_key, fingerprint, trusted_by, trusted_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8) ON CONFLICT (host_id) DO UPDATE SET address = excluded.address, port = excluded.port, key_type = excluded.key_type, public_key = excluded.public_key, fingerprint = excluded.fingerprint, trusted_by = excluded.trusted_by, trusted_at = excluded.trusted_at`,
		item.HostID, item.Address, item.Port, item.KeyType, base64.StdEncoding.EncodeToString(key.Marshal()), item.Fingerprint, item.TrustedBy, item.TrustedAt)
	if err != nil {
		return TrustedHostKey{}, err
	}
	return item, nil
}

// Reset forgets the key trusted for hostID. It reports whether one existed.
func (s *TrustedHostKeyStore) Reset(ctx context.Context, hostID string) (bool, error) {
	result, err := s.db.ExecContext(ctx, `DELETE FROM ssh_trusted_host_keys WHERE host_id = $1`, hostID)
	if err != nil {
		return false, err
	}
	affected, _ := result.RowsAffected()
	return affected > 0, nil
}

func decodeHostKey(encoded string) (ssh.PublicKey, error) {
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil, err
	}
	return ssh.ParsePublicKey(raw)
}

func splitHostname(hostname string) (string, int, bool) {
	host, portText, err := net.SplitHostPort(hostname)
	if err != nil {
		return "", 0, false
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port < 1 || port > 65535 {
		return "", 0, false
	}
	return host, port, true
}

var errHostKeyCaptured = errors.New("host key captured")

// ScanHostKey connects to address:port, reads the host key the server
// presents and disconnects before authenticating. It sends no credential.
func ScanHostKey(ctx context.Context, address string, port int, timeout time.Duration) (ssh.PublicKey, error) {
	if strings.TrimSpace(address) == "" || port < 1 || port > 65535 {
		return nil, fmt.Errorf("%w: address or port is invalid", ErrSSHConnect)
	}
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	target := net.JoinHostPort(strings.TrimSpace(address), strconv.Itoa(port))
	dialer := net.Dialer{Timeout: timeout}
	conn, err := dialer.DialContext(ctx, "tcp", target)
	if err != nil {
		if ctx.Err() != nil || isTimeout(err) {
			return nil, fmt.Errorf("%w: %v", ErrTimeout, err)
		}
		return nil, fmt.Errorf("%w: %v", ErrSSHConnect, err)
	}
	defer conn.Close()
	deadline, _ := ctx.Deadline()
	_ = conn.SetDeadline(deadline)
	var captured ssh.PublicKey
	config := &ssh.ClientConfig{User: "panel-host-key-check", HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
		captured = key
		return errHostKeyCaptured
	}, Timeout: timeout}
	_, _, _, err = ssh.NewClientConn(conn, target, config)
	if captured != nil {
		return captured, nil
	}
	if err != nil && isTimeout(err) {
		return nil, fmt.Errorf("%w: %v", ErrTimeout, err)
	}
	return nil, fmt.Errorf("%w: %v", ErrSSHConnect, err)
}
