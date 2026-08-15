//go:build integration

package remote

import (
	"context"
	"errors"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestRealDirectSSHReadOnlyCommands(t *testing.T) {
	host := os.Getenv("V4_SSH_HOST")
	user := os.Getenv("V4_SSH_USER")
	password := os.Getenv("V4_SSH_PASSWORD")
	fingerprint := os.Getenv("V4_SSH_FINGERPRINT")
	if host == "" || user == "" || password == "" || fingerprint == "" {
		t.Skip("set V4_SSH_HOST, V4_SSH_USER, V4_SSH_PASSWORD and V4_SSH_FINGERPRINT for real SSH validation")
	}
	port, err := strconv.Atoi(os.Getenv("V4_SSH_PORT"))
	if err != nil || port == 0 {
		port = 22
	}
	client := NewSSHClient(SSHClientOptions{ConnectTimeout: 5 * time.Second, HandshakeTimeout: 5 * time.Second, CommandTimeout: 10 * time.Second})
	connection := Connection{Address: host, Port: port, Username: user, password: password}
	sshConnection, err := client.Connect(context.Background(), connection, NewFingerprintHostKeyCallback(map[string]string{host + ":" + strconv.Itoa(port): fingerprint}))
	if err != nil {
		t.Fatalf("V4 Go SSH connection failed: %v", err)
	}
	defer sshConnection.Close()
	output, err := sshConnection.Run(context.Background(), "hostname; whoami; uname -a; uptime")
	if err != nil {
		t.Fatal("V4 Go SSH read-only command failed")
	}
	for _, marker := range []string{user} {
		if !strings.Contains(output, marker) {
			t.Fatalf("SSH output did not contain expected identity marker")
		}
	}
}

func TestRealDirectSSHRejectsInvalidConnectionState(t *testing.T) {
	host := os.Getenv("V4_SSH_HOST")
	user := os.Getenv("V4_SSH_USER")
	password := os.Getenv("V4_SSH_PASSWORD")
	fingerprint := os.Getenv("V4_SSH_FINGERPRINT")
	if host == "" || user == "" || password == "" || fingerprint == "" {
		t.Skip("set V4_SSH_HOST, V4_SSH_USER, V4_SSH_PASSWORD and V4_SSH_FINGERPRINT for real SSH validation")
	}
	port, err := strconv.Atoi(os.Getenv("V4_SSH_PORT"))
	if err != nil || port == 0 {
		port = 22
	}
	connection := Connection{Address: host, Port: port, Username: user, password: password}
	validCallback := NewFingerprintHostKeyCallback(map[string]string{host + ":" + strconv.Itoa(port): fingerprint})
	client := NewSSHClient(SSHClientOptions{ConnectTimeout: 5 * time.Second, HandshakeTimeout: 5 * time.Second})
	wrongCallback := NewFingerprintHostKeyCallback(map[string]string{host + ":" + strconv.Itoa(port): "SHA256:invalid"})
	if _, err = client.Connect(context.Background(), connection, wrongCallback); !errors.Is(err, ErrSSHHostKey) {
		t.Fatalf("invalid host key error = %v", err)
	}
	badPassword := connection
	badPassword.password = password + "-invalid"
	if _, err = client.Connect(context.Background(), badPassword, validCallback); !errors.Is(err, ErrSSHAuth) {
		t.Fatalf("invalid password error = %v", err)
	}
	timeoutClient := NewSSHClient(SSHClientOptions{ConnectTimeout: 5 * time.Second, HandshakeTimeout: time.Nanosecond})
	if _, err = timeoutClient.Connect(context.Background(), connection, validCallback); !errors.Is(err, ErrTimeout) {
		t.Fatalf("handshake timeout error = %v", err)
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err = client.Connect(cancelled, connection, validCallback); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled context error = %v", err)
	}
}
