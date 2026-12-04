// Package remote resolves authorized Host transport channels without exposing credentials to handlers.
package remote

import (
	"context"
	"errors"
	"fmt"

	"github.com/dapenginfo/server-panel-v4/internal/credentials"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

var ErrAgentChannelRequired = errors.New("host requires an agent channel")
var ErrDirectModeInvalid = errors.New("host connection mode is invalid for direct SSH")

// Connection is short-lived, in-memory Direct SSH connection material.
// It must not be serialized, logged, or retained after its consuming operation finishes.
type Connection struct {
	HostID, Address, Username string
	Port                      int
	password, privateKey      string
}

// DirectResolver is the only seam for resolving an authorized Direct SSH connection.
type DirectResolver struct {
	hosts       *hosts.AccessResolver
	credentials *credentials.Resolver
}

func NewDirectResolver(hostAccess *hosts.AccessResolver, credentialResolver *credentials.Resolver) *DirectResolver {
	return &DirectResolver{hosts: hostAccess, credentials: credentialResolver}
}

func (r *DirectResolver) Resolve(ctx context.Context, user hosts.User, hostID string) (Connection, error) {
	if err := ctx.Err(); err != nil {
		return Connection{}, err
	}
	if r == nil || r.hosts == nil || r.credentials == nil {
		return Connection{}, errors.New("direct connection resolver is not configured")
	}
	host, err := r.hosts.AuthorizeHost(user, hostID)
	if err != nil {
		return Connection{}, fmt.Errorf("%w: %w", ErrUnauthorized, err)
	}
	if host.ConnectionMode == "agent" {
		return Connection{}, ErrAgentChannelRequired
	}
	if host.ConnectionMode != "direct" {
		return Connection{}, ErrDirectModeInvalid
	}
	if host.SSHPort < 1 || host.SSHPort > 65535 {
		return Connection{}, fmt.Errorf("direct SSH port is invalid")
	}
	if host.CredentialID == "" {
		return Connection{}, ErrCredentialMissing
	}
	secret, err := r.credentials.Resolve(host.CredentialID)
	if err != nil {
		return Connection{}, fmt.Errorf("resolve direct SSH credential: %w", err)
	}
	return Connection{HostID: host.ID, Address: host.Address, Port: host.SSHPort, Username: secret.Username, password: secret.Password, privateKey: secret.PrivateKey}, nil
}

// ErrNoRescueCredential: an Agent host with no saved SSH credential, so the
// panel has no way in while its Agent is down.
var ErrNoRescueCredential = errors.New("no SSH credential is saved for this Agent host")

// ResolveRescue resolves the saved SSH connection of an Agent host, for
// restarting or reinstalling its Agent when the Agent itself is down. It
// accepts Agent hosts only: Direct hosts use Resolve.
func (r *DirectResolver) ResolveRescue(ctx context.Context, user hosts.User, hostID string) (Connection, error) {
	if err := ctx.Err(); err != nil {
		return Connection{}, err
	}
	if r == nil || r.hosts == nil || r.credentials == nil {
		return Connection{}, errors.New("direct connection resolver is not configured")
	}
	host, err := r.hosts.AuthorizeHost(user, hostID)
	if err != nil {
		return Connection{}, fmt.Errorf("%w: %w", ErrUnauthorized, err)
	}
	if host.ConnectionMode != "agent" {
		return Connection{}, ErrDirectModeInvalid
	}
	if host.CredentialID == "" {
		return Connection{}, ErrNoRescueCredential
	}
	port := host.SSHPort
	if port == 0 {
		port = 22
	}
	if port < 1 || port > 65535 {
		return Connection{}, fmt.Errorf("direct SSH port is invalid")
	}
	secret, err := r.credentials.Resolve(host.CredentialID)
	if err != nil {
		return Connection{}, fmt.Errorf("resolve direct SSH credential: %w", err)
	}
	return Connection{HostID: host.ID, Address: host.Address, Port: port, Username: secret.Username, password: secret.Password, privateKey: secret.PrivateKey}, nil
}
