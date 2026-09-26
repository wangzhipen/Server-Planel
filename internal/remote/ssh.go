package remote

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

var (
	ErrUnauthorized      = errors.New("remote operation is unauthorized")
	ErrCredentialMissing = errors.New("SSH credential is missing")
	ErrSSHConnect        = errors.New("SSH connection failed")
	ErrSSHAuth           = errors.New("SSH authentication failed")
	ErrSSHHostKey        = errors.New("SSH host key verification failed")
	ErrTimeout           = errors.New("remote operation timed out")
	ErrCloudInit         = errors.New("cloud-init did not reach the completed state")
)

type SSHClientOptions struct {
	ConnectTimeout   time.Duration
	HandshakeTimeout time.Duration
	CommandTimeout   time.Duration
	MaxCommandOutput int64
}

type SSHClient struct{ options SSHClientOptions }

func NewSSHClient(options SSHClientOptions) *SSHClient {
	if options.ConnectTimeout <= 0 {
		// Busy managed hosts can take a few seconds before sshd accepts a
		// connection. Keep the default bounded, but avoid reporting a healthy
		// host as unavailable during a transient handshake backlog.
		options.ConnectTimeout = 20 * time.Second
	}
	if options.HandshakeTimeout <= 0 {
		options.HandshakeTimeout = 20 * time.Second
	}
	if options.CommandTimeout <= 0 {
		options.CommandTimeout = 30 * time.Second
	}
	if options.MaxCommandOutput <= 0 {
		options.MaxCommandOutput = 2 << 20
	}
	return &SSHClient{options: options}
}

// Test performs a short-lived SSH handshake using credentials supplied for
// this request. The material is never persisted or returned to callers.
func (c *SSHClient) Test(ctx context.Context, address string, port int, username, password, privateKey string, hostKeyCallback ssh.HostKeyCallback) error {
	connection := Connection{Address: strings.TrimSpace(address), Port: port, Username: strings.TrimSpace(username), password: password, privateKey: privateKey}
	connected, err := c.Connect(ctx, connection, hostKeyCallback)
	if err != nil {
		return err
	}
	return connected.Close()
}

// VerifyCloudInit waits for the guest's first-boot initialization to finish
// using a fixed, non-user-controlled command. It is used before the executor
// ejects NoCloud media that contains bootstrap material.
func (c *SSHClient) VerifyCloudInit(ctx context.Context, address string, port int, username, privateKey string, hostKeyCallback ssh.HostKeyCallback) error {
	connection := Connection{Address: strings.TrimSpace(address), Port: port, Username: strings.TrimSpace(username), privateKey: privateKey}
	connected, err := c.Connect(ctx, connection, hostKeyCallback)
	if err != nil {
		return err
	}
	defer connected.Close()
	output, err := connected.Run(ctx, "sudo -n cloud-init status --wait")
	if err != nil {
		return err
	}
	if !strings.Contains(output, "status: done") {
		return ErrCloudInit
	}
	return nil
}

// NewFingerprintHostKeyCallback creates a strict callback from host[:port] to SHA256 fingerprint.
// An empty allowlist rejects every key.
func NewFingerprintHostKeyCallback(fingerprints map[string]string) ssh.HostKeyCallback {
	allowed := make(map[string]string, len(fingerprints))
	for host, fingerprint := range fingerprints {
		allowed[strings.TrimSpace(host)] = strings.TrimSpace(fingerprint)
	}
	return func(hostname string, _ net.Addr, key ssh.PublicKey) error {
		actual := ssh.FingerprintSHA256(key)
		if expected := allowed[hostname]; expected != "" && expected == actual {
			return nil
		}
		if host, _, err := net.SplitHostPort(hostname); err == nil {
			if expected := allowed[host]; expected != "" && expected == actual {
				return nil
			}
		}
		return fmt.Errorf("%w: fingerprint mismatch (%s)", ErrSSHHostKey, actual)
	}
}

type SSHConnection struct {
	client  *ssh.Client
	options SSHClientOptions
	release func() error
}

type Terminal struct {
	session *ssh.Session
	input   io.WriteCloser
	output  *io.PipeReader
	close   func()
}

func (c *SSHClient) Connect(ctx context.Context, connection Connection, hostKeyCallback ssh.HostKeyCallback) (*SSHConnection, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if hostKeyCallback == nil {
		return nil, ErrSSHHostKey
	}
	if connection.Address == "" || connection.Port < 1 || connection.Port > 65535 {
		return nil, fmt.Errorf("%w: address or port is invalid", ErrSSHConnect)
	}
	if connection.Username == "" || (connection.password == "" && connection.privateKey == "") {
		return nil, ErrSSHAuth
	}
	authMethods, err := authMethods(connection)
	if err != nil {
		return nil, err
	}
	config := &ssh.ClientConfig{User: connection.Username, Auth: authMethods, HostKeyCallback: hostKeyCallback, Timeout: c.options.HandshakeTimeout}
	address := net.JoinHostPort(connection.Address, fmt.Sprintf("%d", connection.Port))
	dialer := net.Dialer{Timeout: c.options.ConnectTimeout}
	netConn, err := dialer.DialContext(ctx, "tcp", address)
	if err != nil {
		if errors.Is(ctx.Err(), context.Canceled) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, ctx.Err()
		}
		if errors.Is(err, context.DeadlineExceeded) || isTimeout(err) {
			return nil, fmt.Errorf("%w: %v", ErrTimeout, err)
		}
		return nil, fmt.Errorf("%w: %v", ErrSSHConnect, err)
	}
	deadline := time.Now().Add(c.options.HandshakeTimeout)
	_ = netConn.SetDeadline(deadline)
	handshakeDone := make(chan struct{})
	cancelWatcherDone := make(chan struct{})
	go func() {
		defer close(cancelWatcherDone)
		select {
		case <-ctx.Done():
			_ = netConn.Close()
		case <-handshakeDone:
		}
	}()
	clientConn, channels, requests, err := ssh.NewClientConn(netConn, address, config)
	close(handshakeDone)
	<-cancelWatcherDone
	if err != nil {
		_ = netConn.Close()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if strings.Contains(strings.ToLower(err.Error()), "host key") || strings.Contains(strings.ToLower(err.Error()), "knownhosts") {
			return nil, fmt.Errorf("%w: %v", ErrSSHHostKey, err)
		}
		if strings.Contains(strings.ToLower(err.Error()), "authenticate") {
			return nil, fmt.Errorf("%w: %v", ErrSSHAuth, err)
		}
		if isTimeout(err) {
			return nil, fmt.Errorf("%w: %v", ErrTimeout, err)
		}
		return nil, fmt.Errorf("%w: %v", ErrSSHConnect, err)
	}
	if err := ctx.Err(); err != nil {
		_ = clientConn.Close()
		return nil, err
	}
	_ = netConn.SetDeadline(time.Time{})
	return &SSHConnection{client: ssh.NewClient(clientConn, channels, requests), options: c.options}, nil
}

func authMethods(connection Connection) ([]ssh.AuthMethod, error) {
	methods := make([]ssh.AuthMethod, 0, 2)
	if connection.password != "" {
		methods = append(methods, ssh.Password(connection.password))
	}
	if connection.privateKey != "" {
		signer, err := ssh.ParsePrivateKey([]byte(connection.privateKey))
		if err != nil {
			return nil, fmt.Errorf("%w: private key is invalid", ErrSSHAuth)
		}
		methods = append(methods, ssh.PublicKeys(signer))
	}
	if len(methods) == 0 {
		return nil, ErrSSHAuth
	}
	return methods, nil
}

func (c *SSHConnection) Close() error {
	if c == nil || c.client == nil {
		return nil
	}
	if c.release != nil {
		release := c.release
		c.release = nil
		c.client = nil
		return release()
	}
	err := c.client.Close()
	c.client = nil
	return err
}

// OpenSFTP opens the standard SFTP subsystem over the already authenticated
// SSH transport. Callers retain the existing strict host-key and credential
// boundary established by Connect; neither material is exposed to the file
// protocol.
func (c *SSHConnection) OpenSFTP() (*sftp.Client, error) {
	if c == nil || c.client == nil {
		return nil, ErrSSHConnect
	}
	client, err := sftp.NewClient(c.client, sftp.UseConcurrentReads(true), sftp.UseConcurrentWrites(false))
	if err != nil {
		return nil, fmt.Errorf("%w: open SFTP subsystem: %v", ErrSSHConnect, err)
	}
	return client, nil
}

func (c *SSHConnection) OpenTerminal(columns, rows int) (*Terminal, error) {
	if c == nil || c.client == nil {
		return nil, ErrSSHConnect
	}
	if columns < 1 || rows < 1 || columns > 500 || rows > 500 {
		return nil, errors.New("terminal dimensions are invalid")
	}
	session, err := c.client.NewSession()
	if err != nil {
		return nil, fmt.Errorf("%w: create terminal session: %v", ErrSSHConnect, err)
	}
	input, err := session.StdinPipe()
	if err != nil {
		session.Close()
		return nil, fmt.Errorf("%w: create terminal input: %v", ErrSSHConnect, err)
	}
	reader, writer := io.Pipe()
	session.Stdout = writer
	session.Stderr = writer
	if err = session.RequestPty("xterm-256color", rows, columns, ssh.TerminalModes{ssh.ECHO: 1, ssh.TTY_OP_ISPEED: 14400, ssh.TTY_OP_OSPEED: 14400}); err != nil {
		session.Close()
		reader.Close()
		writer.Close()
		return nil, fmt.Errorf("%w: request PTY: %v", ErrSSHConnect, err)
	}
	if err = session.Start("/bin/sh -l -i"); err != nil {
		session.Close()
		reader.Close()
		writer.Close()
		return nil, fmt.Errorf("%w: start shell: %v", ErrSSHConnect, err)
	}
	go func() {
		_ = session.Wait()
		_ = writer.Close()
	}()
	return &Terminal{session: session, input: input, output: reader, close: func() { _ = writer.Close() }}, nil
}

func (t *Terminal) Input() io.Writer  { return t.input }
func (t *Terminal) Output() io.Reader { return t.output }
func (t *Terminal) Resize(columns, rows int) error {
	if t == nil || t.session == nil {
		return ErrSSHConnect
	}
	if columns < 1 || rows < 1 || columns > 500 || rows > 500 {
		return errors.New("terminal dimensions are invalid")
	}
	return t.session.WindowChange(rows, columns)
}
func (t *Terminal) Close() error {
	if t == nil {
		return nil
	}
	if t.close != nil {
		t.close()
		t.close = nil
	}
	if t.input != nil {
		_ = t.input.Close()
	}
	if t.session != nil {
		return t.session.Close()
	}
	return nil
}

func (c *SSHConnection) Run(ctx context.Context, command string) (string, error) {
	return c.RunWithEnv(ctx, command, nil)
}

// RunWithEnv executes a fixed, server-generated command with transient
// environment values. Values are sent through SSH session requests instead of
// being interpolated into the command line, which keeps database passwords out
// of shell history, argv, and command logs.
func (c *SSHConnection) RunWithEnv(ctx context.Context, command string, environment map[string]string) (string, error) {
	if c == nil || c.client == nil {
		return "", ErrSSHConnect
	}
	if strings.TrimSpace(command) == "" {
		return "", errors.New("remote command is empty")
	}
	session, err := c.client.NewSession()
	if err != nil {
		return "", fmt.Errorf("%w: create SSH session: %v", ErrSSHConnect, err)
	}
	defer session.Close()
	for key, value := range environment {
		if err := session.Setenv(key, value); err != nil {
			return "", fmt.Errorf("%w: set environment: %v", ErrSSHConnect, err)
		}
	}
	var output bytes.Buffer
	limited := &limitedWriter{writer: &output, remaining: c.options.MaxCommandOutput}
	session.Stdout = limited
	session.Stderr = limited
	done := make(chan error, 1)
	go func() { done <- session.Run(command) }()
	timer := time.NewTimer(c.options.CommandTimeout)
	defer timer.Stop()
	select {
	case err := <-done:
		if err != nil {
			return output.String(), fmt.Errorf("%w: %v", ErrSSHConnect, err)
		}
		return output.String(), nil
	case <-ctx.Done():
		_ = session.Close()
		return output.String(), ctx.Err()
	case <-timer.C:
		_ = session.Close()
		return output.String(), ErrTimeout
	}
}

type limitedWriter struct {
	writer    io.Writer
	remaining int64
}

func (w *limitedWriter) Write(data []byte) (int, error) {
	originalLength := len(data)
	if w.remaining <= 0 {
		return originalLength, nil
	}
	if int64(len(data)) > w.remaining {
		data = data[:w.remaining]
	}
	n, err := w.writer.Write(data)
	w.remaining -= int64(n)
	return originalLength, err
}

func isTimeout(err error) bool {
	var netErr net.Error
	return errors.As(err, &netErr) && netErr.Timeout()
}
