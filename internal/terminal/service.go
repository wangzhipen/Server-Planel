package terminal

import (
	"context"
	"fmt"

	"github.com/dapenginfo/server-panel-v4/internal/hostconnection"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/remote"
	"golang.org/x/crypto/ssh"
)

// Service owns the Direct SSH-to-PTY lifecycle used by all terminal transports.
type Service struct {
	HostConnections *hostconnection.Manager
	Direct          *remote.DirectResolver
	SSH             remote.Connector
	HostKey         ssh.HostKeyCallback
}

type LiveSession struct {
	connection *remote.SSHConnection
	Terminal   *remote.Terminal
}

func (s *Service) Open(ctx context.Context, user hosts.User, hostID string, columns, rows int) (*LiveSession, error) {
	if s == nil || s.Direct == nil || s.SSH == nil || s.HostKey == nil {
		return nil, fmt.Errorf("terminal service is not configured")
	}
	var sshConnection *remote.SSHConnection
	var err error
	if s.HostConnections != nil {
		sshConnection, err = s.HostConnections.ConnectDirect(ctx, user, hostID, s.HostKey)
	} else {
		connection, resolveErr := s.Direct.Resolve(ctx, user, hostID)
		if resolveErr != nil {
			return nil, resolveErr
		}
		sshConnection, err = s.SSH.Connect(ctx, connection, s.HostKey)
	}
	if err != nil {
		return nil, err
	}
	terminal, err := sshConnection.OpenTerminal(columns, rows)
	if err != nil {
		_ = sshConnection.Close()
		return nil, err
	}
	return &LiveSession{connection: sshConnection, Terminal: terminal}, nil
}

func (s *LiveSession) Close() {
	if s == nil {
		return
	}
	if s.Terminal != nil {
		_ = s.Terminal.Close()
	}
	if s.connection != nil {
		_ = s.connection.Close()
	}
}
