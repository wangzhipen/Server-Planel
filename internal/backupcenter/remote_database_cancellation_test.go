package backupcenter

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"net"
	"strconv"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/credentials"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/remote"
	"golang.org/x/crypto/ssh"
)

func TestPrivateDatabaseStageBlockedSFTPHonorsCancellation(t *testing.T) {
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	config := &ssh.ServerConfig{PasswordCallback: func(meta ssh.ConnMetadata, password []byte) (*ssh.Permissions, error) {
		if meta.User() != "fixture" || string(password) != "fixture-only-secret" {
			return nil, ssh.ErrNoAuth
		}
		return nil, nil
	}}
	config.AddHostKey(signer)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	blocked := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		server, channels, requests, err := ssh.NewServerConn(conn, config)
		if err != nil {
			return
		}
		defer server.Close()
		go ssh.DiscardRequests(requests)
		for incoming := range channels {
			channel, reqs, err := incoming.Accept()
			if err != nil {
				return
			}
			for request := range reqs {
				if request.Type == "subsystem" {
					request.Reply(true, nil)
					close(blocked)
					// Accept SFTP but never answer INIT: the production OpenSFTP call
					// cannot complete until its dedicated transport is cancelled.
					var buffer [32]byte
					for {
						if _, err := channel.Read(buffer[:]); err != nil {
							return
						}
					}
				}
				request.Reply(false, nil)
			}
		}
	}()
	_, portText, _ := net.SplitHostPort(listener.Addr().String())
	port, _ := strconv.Atoi(portText)
	hostRepo := hosts.NewMemoryRepository(hosts.Host{ID: "fixture-host", Address: "127.0.0.1", SSHPort: port, ConnectionMode: "direct", CredentialID: "fixture-ssh", Enabled: true})
	creds, err := credentials.NewResolver(credentials.NewMemoryRepository(), base64.StdEncoding.EncodeToString(make([]byte, 32)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := creds.Store("fixture-ssh", "fixture", "fixture-only-secret", ""); err != nil {
		t.Fatal(err)
	}
	access := hosts.NewAccessResolver(hostRepo, nil)
	executor := NewRemoteDatabaseExecutor(RemoteDatabaseExecutorOptions{Direct: remote.NewDirectResolver(access, creds), SSH: remote.NewSSHClient(remote.SSHClientOptions{}), HostKey: ssh.FixedHostKey(signer.PublicKey())})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	result := make(chan error, 1)
	go func() {
		_, err := executor.prepareRemotePath(ctx, hosts.User{ID: "admin", Role: "admin"}, remoteDatabaseSource{source: Source{HostID: "fixture-host"}}, "direct", "backup")
		result <- err
	}()
	select {
	case <-blocked:
	case <-time.After(3 * time.Second):
		t.Fatal("production SFTP request did not reach blocking fixture")
	}
	cancel()
	select {
	case err := <-result:
		if err == nil {
			t.Fatal("cancelled blocked SFTP reported success")
		}
	case <-time.After(time.Second):
		t.Fatal("private staging remained blocked after cancellation")
	}
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("cancelled dedicated SSH transport leaked")
	}

}
