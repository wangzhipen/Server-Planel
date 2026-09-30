package remote

import (
	"bytes"
	"context"
	"errors"
	"net"
	"strings"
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

func TestCloudInitStatusFailureRetainsOnlyValidatedModuleName(t *testing.T) {
	output := "status: error\nerrors:\n - ('scripts_user', ProcessExecutionError('secret=/root/private'))\nrecoverable_errors:\n - ('some_module', 'ignored')\n"
	err := cloudInitStatusFailure(output)
	if !errors.Is(err, ErrCloudInit) {
		t.Fatalf("error=%v, want ErrCloudInit", err)
	}
	if got := CloudInitFailureModule(err); got != "scripts_user" {
		t.Fatalf("module=%q, want scripts_user", got)
	}
	if got := CloudInitFailureState(err); got != "error" {
		t.Fatalf("state=%q, want error", got)
	}
	if got, known := CloudInitFailureCount(err); !known || got != 1 {
		t.Fatalf("error count=%d known=%v, want 1 known", got, known)
	}
	if strings.Contains(err.Error(), "secret") || strings.Contains(err.Error(), "/root/private") {
		t.Fatalf("cloud-init error leaked raw guest output: %v", err)
	}
}

func TestCloudInitDoneWithNoErrorsIsAuthoritativeEvenIfCLIExitIsNonzero(t *testing.T) {
	err := cloudInitStatusFailure("status: done\nerrors: []\nrecoverable_errors: []\n")
	if !err.Completed() {
		t.Fatal("a structured done status with a known empty error list must be accepted independently of the CLI exit status")
	}
	if got := CloudInitFailureState(err); got != "done" {
		t.Fatalf("state=%q, want done", got)
	}
	if got, known := CloudInitFailureCount(err); !known || got != 0 {
		t.Fatalf("error count=%d known=%v, want zero known", got, known)
	}
}
