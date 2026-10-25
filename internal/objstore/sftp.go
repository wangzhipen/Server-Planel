package objstore

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// SFTP is a folder on another machine reached over SSH. HostKey pins the
// server's key (an "SHA256:..." fingerprint, as ssh-keygen -l prints it);
// Fingerprint reads it when the target is first saved.
type SFTP struct {
	Host       string
	Port       int
	Username   string
	Password   string
	PrivateKey string
	Path       string
	HostKey    string
}

const sftpTimeout = 15 * time.Second

func (t SFTP) address() (string, error) {
	host := strings.TrimSpace(t.Host)
	if host == "" || strings.ContainsAny(host, " /") {
		return "", fmt.Errorf("%w: SFTP host", ErrInvalid)
	}
	port := t.Port
	if port == 0 {
		port = 22
	}
	if port < 1 || port > 65535 {
		return "", fmt.Errorf("%w: SFTP port", ErrInvalid)
	}
	return net.JoinHostPort(host, strconv.Itoa(port)), nil
}

func (t SFTP) config(check ssh.HostKeyCallback) (*ssh.ClientConfig, error) {
	if strings.TrimSpace(t.Username) == "" {
		return nil, fmt.Errorf("%w: SFTP user", ErrInvalid)
	}
	var methods []ssh.AuthMethod
	if strings.TrimSpace(t.PrivateKey) != "" {
		signer, err := ssh.ParsePrivateKey([]byte(t.PrivateKey))
		if err != nil {
			return nil, fmt.Errorf("%w: the private key cannot be read (a key with a passphrase is not supported)", ErrInvalid)
		}
		methods = append(methods, ssh.PublicKeys(signer))
	}
	if t.Password != "" {
		methods = append(methods, ssh.Password(t.Password))
	}
	if len(methods) == 0 {
		return nil, fmt.Errorf("%w: SFTP needs a password or a private key", ErrInvalid)
	}
	return &ssh.ClientConfig{User: t.Username, Auth: methods, HostKeyCallback: check, Timeout: sftpTimeout}, nil
}

// Fingerprint connects without a pinned key and returns the server's key
// fingerprint, after logging in so that wrong credentials fail here too.
func (t SFTP) Fingerprint(ctx context.Context) (string, error) {
	var seen string
	client, err := t.dial(ctx, func(_ string, _ net.Addr, key ssh.PublicKey) error {
		seen = ssh.FingerprintSHA256(key)
		return nil
	})
	if err != nil {
		return "", err
	}
	client.Close()
	return seen, nil
}

type sftpConn struct {
	ssh  *ssh.Client
	sftp *sftp.Client
}

func (c *sftpConn) Close() {
	c.sftp.Close()
	c.ssh.Close()
}

func (t SFTP) connect(ctx context.Context) (*sftpConn, error) {
	pinned := strings.TrimSpace(t.HostKey)
	if pinned == "" {
		return nil, fmt.Errorf("%w: the SFTP server key is not confirmed yet", ErrInvalid)
	}
	return t.dial(ctx, func(_ string, _ net.Addr, key ssh.PublicKey) error {
		if got := ssh.FingerprintSHA256(key); got != pinned {
			return fmt.Errorf("the SFTP server key changed (now %s, confirmed %s): if the server was reinstalled, save the target again", got, pinned)
		}
		return nil
	})
}

func (t SFTP) dial(ctx context.Context, check ssh.HostKeyCallback) (*sftpConn, error) {
	address, err := t.address()
	if err != nil {
		return nil, err
	}
	config, err := t.config(check)
	if err != nil {
		return nil, err
	}
	dialer := net.Dialer{Timeout: sftpTimeout}
	raw, err := dialer.DialContext(ctx, "tcp", address)
	if err != nil {
		return nil, fmt.Errorf("cannot reach %s: %w", address, err)
	}
	conn, channels, requests, err := ssh.NewClientConn(raw, address, config)
	if err != nil {
		raw.Close()
		return nil, fmt.Errorf("SSH login to %s failed: %w", address, err)
	}
	client := ssh.NewClient(conn, channels, requests)
	files, err := sftp.NewClient(client)
	if err != nil {
		client.Close()
		return nil, fmt.Errorf("the server does not offer SFTP: %w", err)
	}
	return &sftpConn{ssh: client, sftp: files}, nil
}

func (t SFTP) file(name string) (string, error) {
	root := strings.TrimSpace(t.Path)
	if root == "" {
		root = "."
	}
	clean := path.Clean("/" + strings.TrimPrefix(name, "/"))
	if clean == "/" || strings.Contains(name, "..") {
		return "", fmt.Errorf("%w: object name %q", ErrInvalid, name)
	}
	return path.Join(root, clean), nil
}

// sftpWriter writes to a temporary name and renames it on Close, so a cut
// upload never looks like a finished copy.
type sftpWriter struct {
	conn  *sftpConn
	file  *sftp.File
	temp  string
	final string
	err   error
}

func (w *sftpWriter) Write(data []byte) (int, error) {
	if w.err != nil {
		return 0, w.err
	}
	n, err := w.file.Write(data)
	if err != nil {
		w.err = err
	}
	return n, err
}

// Abort drops the upload: the temporary file is removed.
func (w *sftpWriter) Abort(cause error) error {
	if w.err == nil {
		w.err = cause
	}
	return w.Close()
}

func (w *sftpWriter) Close() error {
	defer w.conn.Close()
	closeErr := w.file.Close()
	if w.err == nil {
		w.err = closeErr
	}
	if w.err == nil {
		_ = w.conn.sftp.Remove(w.final)
		w.err = w.conn.sftp.Rename(w.temp, w.final)
	}
	if w.err != nil {
		_ = w.conn.sftp.Remove(w.temp)
	}
	return w.err
}

func (t SFTP) Create(ctx context.Context, name string) (io.WriteCloser, error) {
	final, err := t.file(name)
	if err != nil {
		return nil, err
	}
	conn, err := t.connect(ctx)
	if err != nil {
		return nil, err
	}
	if err := conn.sftp.MkdirAll(path.Dir(final)); err != nil {
		conn.Close()
		return nil, fmt.Errorf("cannot create %s on the SFTP server: %w", path.Dir(final), err)
	}
	temp := final + ".part"
	file, err := conn.sftp.OpenFile(temp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY)
	if err != nil {
		conn.Close()
		return nil, fmt.Errorf("cannot write %s on the SFTP server: %w", temp, err)
	}
	return &sftpWriter{conn: conn, file: file, temp: temp, final: final}, nil
}

type sftpReader struct {
	*sftp.File
	conn *sftpConn
}

func (r sftpReader) Close() error {
	err := r.File.Close()
	r.conn.Close()
	return err
}

func (t SFTP) Open(ctx context.Context, name string) (io.ReadCloser, error) {
	file, err := t.file(name)
	if err != nil {
		return nil, err
	}
	conn, err := t.connect(ctx)
	if err != nil {
		return nil, err
	}
	handle, err := conn.sftp.Open(file)
	if err != nil {
		conn.Close()
		return nil, err
	}
	return sftpReader{File: handle, conn: conn}, nil
}

func (t SFTP) Remove(ctx context.Context, name string) error {
	file, err := t.file(name)
	if err != nil {
		return err
	}
	conn, err := t.connect(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	if err := conn.sftp.Remove(file); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func (t SFTP) Check(ctx context.Context) error {
	writer, err := t.Create(ctx, ".server-panel-check")
	if err != nil {
		return err
	}
	if _, err := writer.Write([]byte("ok")); err != nil {
		writer.Close()
		return err
	}
	if err := writer.Close(); err != nil {
		return err
	}
	return t.Remove(ctx, ".server-panel-check")
}
