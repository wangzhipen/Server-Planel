package remote

import (
	"bytes"
	"context"
	"errors"
	"net"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

func acceptTestHostKey(string, net.Addr, ssh.PublicKey) error { return nil }

func TestSSHClientBusyHostDefaultsStayBounded(t *testing.T) {
	client := NewSSHClient(SSHClientOptions{})
	if client.options.ConnectTimeout != 20*time.Second || client.options.HandshakeTimeout != 20*time.Second || client.options.CommandTimeout != 30*time.Second {
		t.Fatalf("defaults = %#v", client.options)
	}
}

func TestLimitedWriterConsumesInputAfterOutputLimit(t *testing.T) {
	var output bytes.Buffer
	writer := &limitedWriter{writer: &output, remaining: 2}
	n, err := writer.Write([]byte("abc"))
	if err != nil || n != 3 || output.String() != "ab" {
		t.Fatalf("write = %d, %v, %q", n, err, output.String())
	}
}

func TestSSHClientRequiresHostKeyVerification(t *testing.T) {
	client := NewSSHClient(SSHClientOptions{ConnectTimeout: time.Second, HandshakeTimeout: time.Second})
	_, err := client.Connect(context.Background(), Connection{Address: "127.0.0.1", Port: 1, Username: "root", password: "secret"}, nil)
	if !errors.Is(err, ErrSSHHostKey) {
		t.Fatalf("error = %v, want ErrSSHHostKey", err)
	}
}

func TestSSHClientRejectsMissingAuthentication(t *testing.T) {
	client := NewSSHClient(SSHClientOptions{ConnectTimeout: time.Second, HandshakeTimeout: time.Second})
	_, err := client.Connect(context.Background(), Connection{Address: "127.0.0.1", Port: 1, Username: "root"}, acceptTestHostKey)
	if !errors.Is(err, ErrSSHAuth) {
		t.Fatalf("error = %v, want ErrSSHAuth", err)
	}
}

func TestSSHClientHonorsCancelledContextBeforeDial(t *testing.T) {
	client := NewSSHClient(SSHClientOptions{ConnectTimeout: time.Second, HandshakeTimeout: time.Second})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := client.Connect(ctx, Connection{Address: "127.0.0.1", Port: 1, Username: "root", password: "secret"}, acceptTestHostKey)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
}
