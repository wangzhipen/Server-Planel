package remote

import (
	"bytes"
	"errors"
	"net"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

// Host-key failure reasons carried by HostKeyError.
const (
	HostKeyUnknown = "unknown" // no trusted source knows this host: an admin may confirm the key
	HostKeyChanged = "changed" // a trusted key exists and the server presented another one
	HostKeyLookup  = "lookup"  // the trusted-key store could not be read
)

// HostKeyError says why a host key was refused and which key the server
// presented, so the panel can show its fingerprint for confirmation. It
// matches ErrSSHHostKey with errors.Is.
type HostKeyError struct {
	Reason      string
	KeyType     string
	Fingerprint string
	cause       error
}

func (e *HostKeyError) Error() string {
	message := "SSH host key verification failed"
	switch e.Reason {
	case HostKeyChanged:
		message += ": host key changed"
	case HostKeyLookup:
		message += ": trusted host key lookup failed"
	default:
		message += ": host is not present in a trusted host-key source"
	}
	if e.Fingerprint != "" {
		message += " (" + e.KeyType + " " + e.Fingerprint + ")"
	}
	return message
}

func (e *HostKeyError) Unwrap() []error {
	if e.cause != nil {
		return []error{ErrSSHHostKey, e.cause}
	}
	return []error{ErrSSHHostKey}
}

// AsHostKeyError returns the HostKeyError inside err, if there is one.
func AsHostKeyError(err error) (*HostKeyError, bool) {
	var target *HostKeyError
	if errors.As(err, &target) && target != nil {
		return target, true
	}
	return nil, false
}

func newHostKeyError(reason string, presented ssh.PublicKey, cause error) *HostKeyError {
	result := &HostKeyError{Reason: reason, cause: cause}
	if presented != nil {
		result.KeyType = presented.Type()
		result.Fingerprint = ssh.FingerprintSHA256(presented)
	}
	return result
}

// HostKeyLookup finds the pinned key for "address:port". found=false means
// this source does not know the host.
type HostKeyLookupFunc func(hostname string) (ssh.PublicKey, bool, error)

// WithPinnedHostKeys adds pin sources (VM lab guests, keys an admin confirmed)
// ahead of the configured known_hosts/fingerprint callback. The first source
// that knows the host decides: lookup errors fail closed, and a known pin
// mismatch never falls through to the general callback.
func WithPinnedHostKeys(base ssh.HostKeyCallback, lookups ...HostKeyLookupFunc) ssh.HostKeyCallback {
	return func(hostname string, remote net.Addr, presented ssh.PublicKey) error {
		for _, lookup := range lookups {
			if lookup == nil {
				continue
			}
			pinned, found, err := lookup(hostname)
			if err != nil {
				return newHostKeyError(HostKeyLookup, presented, err)
			}
			if found {
				if pinned == nil || presented == nil || !bytes.Equal(pinned.Marshal(), presented.Marshal()) {
					return newHostKeyError(HostKeyChanged, presented, nil)
				}
				return nil
			}
		}
		if base == nil {
			return newHostKeyError(HostKeyUnknown, presented, nil)
		}
		err := base(hostname, remote, presented)
		if err == nil {
			return nil
		}
		var keyErr *knownhosts.KeyError
		if errors.As(err, &keyErr) && len(keyErr.Want) > 0 {
			return newHostKeyError(HostKeyChanged, presented, err)
		}
		return newHostKeyError(HostKeyUnknown, presented, err)
	}
}
