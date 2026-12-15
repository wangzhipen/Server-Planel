package remote

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"regexp"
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
	ErrSSHRemoteCommand  = errors.New("SSH remote command failed")
	ErrTimeout           = errors.New("remote operation timed out")
	ErrCloudInit         = errors.New("cloud-init did not reach the completed state")
)

var cloudInitModulePattern = regexp.MustCompile(`\(\s*['"]([A-Za-z][A-Za-z0-9_-]{0,63})['"]\s*,`)

// CloudInitStatusError carries only a validated module identifier from
// cloud-init's structured status output. Raw guest diagnostics stay private.
type CloudInitStatusError struct {
	State       string
	Module      string
	ErrorCount  int
	ErrorsKnown bool
}

func (e *CloudInitStatusError) Error() string { return ErrCloudInit.Error() }
func (e *CloudInitStatusError) Unwrap() error { return ErrCloudInit }
func (e *CloudInitStatusError) Completed() bool {
	return e != nil && e.State == "done" && e.ErrorsKnown && e.ErrorCount == 0
}

func CloudInitFailureModule(err error) string {
	var statusErr *CloudInitStatusError
	if errors.As(err, &statusErr) && statusErr != nil {
		return statusErr.Module
	}
	return ""
}

func CloudInitFailureState(err error) string {
	var statusErr *CloudInitStatusError
	if errors.As(err, &statusErr) && statusErr != nil {
		return statusErr.State
	}
	return ""
}

func CloudInitFailureCount(err error) (int, bool) {
	var statusErr *CloudInitStatusError
	if errors.As(err, &statusErr) && statusErr != nil {
		return statusErr.ErrorCount, statusErr.ErrorsKnown
	}
	return 0, false
}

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
// using a fixed, non-user-controlled read-only command. The status file is
// readable by the initialized login user, so this check must not depend on sudo
// being installed or configured in a minimal cloud image.
func (c *SSHClient) VerifyCloudInit(ctx context.Context, address string, port int, username, privateKey string, hostKeyCallback ssh.HostKeyCallback) error {
	connection := Connection{Address: strings.TrimSpace(address), Port: port, Username: strings.TrimSpace(username), privateKey: privateKey}
	connected, err := c.Connect(ctx, connection, hostKeyCallback)
	if err != nil {
		return err
	}
	defer connected.Close()
	output, err := connected.Run(ctx, "cloud-init status --long --wait")
	if err != nil && !errors.Is(err, ErrSSHRemoteCommand) {
		return err
	}
	statusErr := cloudInitStatusFailure(output)
	if !statusErr.Completed() {
		return statusErr
	}
	return nil
}

func cloudInitStatusFailure(output string) *CloudInitStatusError {
	module := ""
	state := "unknown"
	for _, line := range strings.Split(output, "\n") {
		key, value, ok := strings.Cut(strings.TrimSpace(line), ":")
		if ok && strings.TrimSpace(key) == "status" {
			candidate := strings.TrimSpace(value)
			if candidate == "done" || candidate == "error" || candidate == "running" || candidate == "disabled" || candidate == "not run" {
				state = candidate
			}
			break
		}
	}
	errorsKnown := false
	errorCount := 0
	if index := strings.Index(output, "errors:"); index >= 0 {
		errorsKnown = true
		section := output[index+len("errors:"):]
		if end := strings.Index(section, "recoverable_errors:"); end >= 0 {
			section = section[:end]
		}
		trimmed := strings.TrimSpace(section)
		if trimmed != "" && trimmed != "[]" && trimmed != "null" {
			matches := cloudInitModulePattern.FindAllStringSubmatch(section, -1)
			errorCount = len(matches)
			if len(matches) > 0 {
				module = matches[0][1]
			} else {
				errorCount = 1
			}
		}
	}
	return &CloudInitStatusError{State: state, Module: module, ErrorCount: errorCount, ErrorsKnown: errorsKnown}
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
	client    *ssh.Client
	transport net.Conn
	options   SSHClientOptions
	release   func() error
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
		if hostKeyErr, ok := AsHostKeyError(err); ok {
			return nil, hostKeyErr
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
	return &SSHConnection{client: ssh.NewClient(clientConn, channels, requests), transport: netConn, options: c.options}, nil
}

// probeIdle verifies a pooled transport before it is handed back after an idle
// period. A guest can shut down and restart while its SSH client remains cached;
// a bounded SSH global request detects that dead transport without accepting a
// new host key or running a guest command.
func (c *SSHConnection) probeIdle(ctx context.Context, timeout time.Duration) error {
	if c == nil || c.client == nil || c.transport == nil {
		return ErrSSHConnect
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if timeout <= 0 {
		timeout = 2 * time.Second
	}
	deadline := time.Now().Add(timeout)
	if ctxDeadline, ok := ctx.Deadline(); ok && ctxDeadline.Before(deadline) {
		deadline = ctxDeadline
	}
	if err := c.transport.SetDeadline(deadline); err != nil {
		return fmt.Errorf("%w: pooled SSH transport is closed", ErrSSHConnect)
	}
	defer c.transport.SetDeadline(time.Time{})
	_, _, err := c.client.SendRequest("keepalive@openssh.com", true, nil)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	if err != nil {
		return fmt.Errorf("%w: pooled SSH transport is no longer responsive", ErrSSHConnect)
	}
	return nil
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
// DialLocal opens a TCP stream from the remote host to address (normally a
// loopback service such as a localhost-only VNC server).
func (c *SSHConnection) DialLocal(address string) (net.Conn, error) {
	if c == nil || c.client == nil {
		return nil, ErrSSHConnect
	}
	return c.client.Dial("tcp", address)
}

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

// RunInput executes a server-owned fixed command and streams a small bounded
// request body to its standard input. It is used for the structured Docker
// broker; caller data is never interpolated into the remote command string.
func (c *SSHConnection) RunInput(ctx context.Context, command string, input []byte) (string, error) {
	return c.RunInputWithTimeout(ctx, command, input, 0)
}

func (c *SSHConnection) RunInputWithTimeout(ctx context.Context, command string, input []byte, timeout time.Duration) (string, error) {
	if len(input) > 64<<10 {
		return "", errors.New("remote command input is invalid")
	}
	return c.runInput(ctx, command, input, timeout)
}

// RunScript runs a fixed command like Run. A command longer than the remote
// kernel accepts as one exec argument (128 KiB) is sent on standard input to
// a POSIX shell that reads it whole before running it.
func (c *SSHConnection) RunScript(ctx context.Context, command string, maxArgument int) (string, error) {
	if len(command) <= maxArgument {
		return c.Run(ctx, command)
	}
	if len(command) > 4<<20 {
		return "", errors.New("remote command input is invalid")
	}
	return c.runInput(ctx, `sh -c 'C=$(cat); eval "$C"'`, []byte(command), 0)
}

func (c *SSHConnection) runInput(ctx context.Context, command string, input []byte, timeout time.Duration) (string, error) {
	if c == nil || c.client == nil {
		return "", ErrSSHConnect
	}
	if strings.TrimSpace(command) == "" {
		return "", errors.New("remote command input is invalid")
	}
	session, err := c.client.NewSession()
	if err != nil {
		return "", fmt.Errorf("%w: create SSH session: %v", ErrSSHConnect, err)
	}
	defer session.Close()
	stdin, err := session.StdinPipe()
	if err != nil {
		return "", fmt.Errorf("%w: create SSH input: %v", ErrSSHConnect, err)
	}
	var output bytes.Buffer
	limited := &limitedWriter{writer: &output, remaining: c.options.MaxCommandOutput}
	session.Stdout = limited
	session.Stderr = limited
	commandDone := make(chan error, 1)
	go func() { commandDone <- session.Run(command) }()
	inputDone := make(chan error, 1)
	go func() {
		_, writeErr := stdin.Write(input)
		closeErr := stdin.Close()
		inputDone <- errors.Join(writeErr, closeErr)
	}()
	if timeout <= 0 {
		timeout = c.options.CommandTimeout
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	inputFinished, commandFinished := false, false
	for !inputFinished || !commandFinished {
		select {
		case writeErr := <-inputDone:
			inputFinished = true
			if writeErr != nil {
				_ = session.Close()
				return output.String(), fmt.Errorf("%w: write remote command input", ErrSSHConnect)
			}
		case runErr := <-commandDone:
			commandFinished = true
			if runErr != nil {
				return output.String(), fmt.Errorf("%w: %w", ErrSSHConnect, ErrSSHRemoteCommand)
			}
		case <-ctx.Done():
			_ = session.Close()
			return output.String(), ctx.Err()
		case <-timer.C:
			_ = session.Close()
			return output.String(), ErrTimeout
		}
	}
	return output.String(), nil
}

// RunToWriter executes a fixed, server-generated command and streams its
// standard output to stdout (for example an archive written straight into the
// artifact store). Standard error is kept bounded for diagnostics only.
func (c *SSHConnection) RunToWriter(ctx context.Context, command string, stdout io.Writer, timeout time.Duration) error {
	if c == nil || c.client == nil {
		return ErrSSHConnect
	}
	if strings.TrimSpace(command) == "" || stdout == nil {
		return errors.New("remote streaming command is invalid")
	}
	session, err := c.client.NewSession()
	if err != nil {
		return fmt.Errorf("%w: create SSH session: %v", ErrSSHConnect, err)
	}
	defer session.Close()
	var stderr bytes.Buffer
	session.Stdout = stdout
	session.Stderr = &limitedWriter{writer: &stderr, remaining: 8 << 10}
	done := make(chan error, 1)
	go func() { done <- session.Run(command) }()
	if timeout <= 0 {
		timeout = c.options.CommandTimeout
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case runErr := <-done:
		if runErr != nil {
			detail := strings.TrimSpace(stderr.String())
			if detail != "" {
				return fmt.Errorf("%w: %s", ErrSSHRemoteCommand, detail)
			}
			return fmt.Errorf("%w: %v", ErrSSHRemoteCommand, runErr)
		}
		return nil
	case <-ctx.Done():
		_ = session.Close()
		return ctx.Err()
	case <-timer.C:
		_ = session.Close()
		return ErrTimeout
	}
}

// RunFromReader executes a fixed, server-generated command and streams stdin
// from reader (for example an archive restored from the artifact store).
// Output is kept bounded for diagnostics only.
func (c *SSHConnection) RunFromReader(ctx context.Context, command string, stdin io.Reader, timeout time.Duration) (string, error) {
	if c == nil || c.client == nil {
		return "", ErrSSHConnect
	}
	if strings.TrimSpace(command) == "" || stdin == nil {
		return "", errors.New("remote streaming command is invalid")
	}
	session, err := c.client.NewSession()
	if err != nil {
		return "", fmt.Errorf("%w: create SSH session: %v", ErrSSHConnect, err)
	}
	defer session.Close()
	var output bytes.Buffer
	limited := &limitedWriter{writer: &output, remaining: 16 << 10}
	session.Stdout = limited
	session.Stderr = limited
	session.Stdin = stdin
	done := make(chan error, 1)
	go func() { done <- session.Run(command) }()
	if timeout <= 0 {
		timeout = c.options.CommandTimeout
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case runErr := <-done:
		if runErr != nil {
			if detail := strings.TrimSpace(output.String()); detail != "" {
				return output.String(), fmt.Errorf("%w: %s", ErrSSHRemoteCommand, detail)
			}
			return output.String(), fmt.Errorf("%w: %v", ErrSSHRemoteCommand, runErr)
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
			return output.String(), fmt.Errorf("%w: %w", ErrSSHConnect, ErrSSHRemoteCommand)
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
