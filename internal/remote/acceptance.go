package remote

import (
	"errors"
	"net"
	"strings"
)

// NewAcceptancePasswordConnection creates short-lived in-memory SSH material
// for the disposable acceptance adapter. It is intentionally separate from
// production credential resolution and never serializes the password.
func NewAcceptancePasswordConnection(address string, port int, username, password string) (Connection, error) {
	address = strings.TrimSpace(address)
	username = strings.TrimSpace(username)
	if net.ParseIP(address) == nil || port < 1 || port > 65535 {
		return Connection{}, errors.New("acceptance SSH target must be an IP and valid port")
	}
	if username == "" || password == "" {
		return Connection{}, ErrCredentialMissing
	}
	return Connection{Address: address, Port: port, Username: username, password: password}, nil
}
