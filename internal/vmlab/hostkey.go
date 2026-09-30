package vmlab

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"golang.org/x/crypto/ssh"
)

// ManagedGuestSSHHostKey resolves a VM's stored SSH identity by its reserved
// address. A stopped VM keeps both its IP lease and pinned host key so the
// start readiness check can authenticate the guest before transitioning the
// durable instance state back to ready.
func ManagedGuestSSHHostKey(ctx context.Context, db *sql.DB, address string) (ssh.PublicKey, bool, error) {
	if db == nil {
		return nil, false, ErrUnavailable
	}
	address = strings.TrimSpace(address)
	if address == "" {
		return nil, false, ErrInvalidInput
	}
	var encoded string
	err := db.QueryRowContext(ctx, `SELECT ssh_host_key FROM vmlab_instances WHERE ipv4=$1 AND state IN ('running','ready','orphaned','stopped') AND ssh_host_key<>'' ORDER BY updated_at DESC LIMIT 1`, address).Scan(&encoded)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	key, _, _, _, err := ssh.ParseAuthorizedKey([]byte(encoded))
	if err != nil {
		return nil, false, err
	}
	return key, true, nil
}
