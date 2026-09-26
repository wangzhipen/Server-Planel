package remote

import (
	"bytes"
	"errors"
	"fmt"
	"net"

	"golang.org/x/crypto/ssh"
)

// WithPinnedHostKeys adds a narrow host-key pin source ahead of the configured
// known_hosts/fingerprint callback. Lookup errors fail closed, and a known pin
// mismatch never falls through to the general callback.
func WithPinnedHostKeys(base ssh.HostKeyCallback, lookup func(string) (ssh.PublicKey, bool, error)) ssh.HostKeyCallback {
	return func(hostname string, remote net.Addr, presented ssh.PublicKey) error {
		if lookup != nil {
			pinned, found, err := lookup(hostname)
			if err != nil {
				return fmt.Errorf("%w: managed host key lookup failed", ErrSSHHostKey)
			}
			if found {
				if pinned == nil || presented == nil || !bytes.Equal(pinned.Marshal(), presented.Marshal()) {
					return fmt.Errorf("%w: managed VM host key changed", ErrSSHHostKey)
				}
				return nil
			}
		}
		if base == nil {
			return errors.Join(ErrSSHHostKey, errors.New("host is not present in a trusted host-key source"))
		}
		return base(hostname, remote, presented)
	}
}
