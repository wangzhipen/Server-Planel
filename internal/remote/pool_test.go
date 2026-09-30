package remote

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"net"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

func TestConnectionPoolRedialsAfterIdleTransportDies(t *testing.T) {
	address, accepted := startSSHKeepaliveTestServer(t)
	host, portText, err := net.SplitHostPort(address)
	if err != nil {
		t.Fatal(err)
	}
	port, err := net.LookupPort("tcp", portText)
	if err != nil {
		t.Fatal(err)
	}
	pool := NewConnectionPool(NewSSHClient(SSHClientOptions{
		ConnectTimeout: time.Second, HandshakeTimeout: time.Second,
	}), ConnectionPoolOptions{ProbeTimeout: 250 * time.Millisecond})
	t.Cleanup(func() { _ = pool.Close() })
	connection := Connection{HostID: "vm-test", Address: host, Port: port, Username: "acceptance", password: "test-secret"}

	first, err := pool.Connect(context.Background(), connection, acceptTestHostKey)
	if err != nil {
		t.Fatalf("first connect: %v", err)
	}
	firstServerTransport := receiveAcceptedSSHTransport(t, accepted)
	if err := first.Close(); err != nil {
		t.Fatalf("release first lease: %v", err)
	}
	if err := firstServerTransport.Close(); err != nil {
		t.Fatalf("simulate guest reboot: %v", err)
	}

	second, err := pool.Connect(context.Background(), connection, acceptTestHostKey)
	if err != nil {
		t.Fatalf("pool did not reconnect after idle transport died: %v", err)
	}
	secondServerTransport := receiveAcceptedSSHTransport(t, accepted)
	defer secondServerTransport.Close()
	if len(pool.Stats()) != 1 || pool.Stats()[connectionPoolKey(connection)] != 1 {
		t.Fatalf("reconnected lease was not tracked: %#v", pool.Stats())
	}
	if err := second.Close(); err != nil {
		t.Fatalf("release second lease: %v", err)
	}

	// A responsive idle connection is reused after its liveness probe instead
	// of opening a fresh SSH transport for every monitoring request.
	third, err := pool.Connect(context.Background(), connection, acceptTestHostKey)
	if err != nil {
		t.Fatalf("reuse healthy connection: %v", err)
	}
	defer third.Close()
	select {
	case extra := <-accepted:
		_ = extra.Close()
		t.Fatal("healthy idle SSH transport was unexpectedly redialed")
	case <-time.After(50 * time.Millisecond):
	}
}

func startSSHKeepaliveTestServer(t *testing.T) (string, <-chan net.Conn) {
	t.Helper()
	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(privateKey)
	if err != nil {
		t.Fatal(err)
	}
	config := &ssh.ServerConfig{PasswordCallback: func(metadata ssh.ConnMetadata, password []byte) (*ssh.Permissions, error) {
		if metadata.User() != "acceptance" || string(password) != "test-secret" {
			return nil, ssh.ErrNoAuth
		}
		return nil, nil
	}}
	config.AddHostKey(signer)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	accepted := make(chan net.Conn, 8)
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		for {
			connection, acceptErr := listener.Accept()
			if acceptErr != nil {
				return
			}
			accepted <- connection
			go func() {
				server, channels, requests, handshakeErr := ssh.NewServerConn(connection, config)
				if handshakeErr != nil {
					_ = connection.Close()
					return
				}
				defer server.Close()
				go ssh.DiscardRequests(requests)
				for channel := range channels {
					_ = channel.Reject(ssh.UnknownChannelType, "probe-only test server")
				}
			}()
		}
	}()
	return listener.Addr().String(), accepted
}

func receiveAcceptedSSHTransport(t *testing.T, accepted <-chan net.Conn) net.Conn {
	t.Helper()
	select {
	case connection := <-accepted:
		return connection
	case <-time.After(3 * time.Second):
		t.Fatal("SSH server did not accept the expected transport")
		return nil
	}
}
