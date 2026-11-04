package objstore

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"hash"
	"io"
	"net"
	"os"
	"path"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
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
	ssh    *ssh.Client
	sftp   *sftp.Client
	raw    net.Conn
	cancel context.CancelFunc
	stop   func() bool
	once   sync.Once
}

func (c *sftpConn) Close() {
	c.once.Do(func() {
		c.cancel()
		c.stop()
		_ = c.raw.Close()
		_ = c.sftp.Close()
		_ = c.ssh.Close()
	})
}

type sftpTransport struct {
	net.Conn
	ctx  context.Context
	idle atomic.Int64
}

func (c *sftpTransport) deadline() time.Time {
	d := time.Now().Add(time.Duration(c.idle.Load()))
	if until, ok := c.ctx.Deadline(); ok && until.Before(d) {
		return until
	}
	return d
}
func (c *sftpTransport) Read(p []byte) (int, error) {
	_ = c.Conn.SetReadDeadline(c.deadline())
	return c.Conn.Read(p)
}
func (c *sftpTransport) Write(p []byte) (int, error) {
	_ = c.Conn.SetWriteDeadline(c.deadline())
	return c.Conn.Write(p)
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
	ctx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	success := false
	defer func() {
		if !success {
			cancel()
		}
	}()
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
	stop := context.AfterFunc(ctx, func() { _ = raw.Close() })
	// A peer sending an occasional banner byte must not extend the handshake
	// budget. This also bounds SFTP subsystem initialization after SSH login.
	handshake := time.AfterFunc(sftpTimeout, func() { _ = raw.Close() })
	defer handshake.Stop()
	defer func() {
		if !success {
			stop()
			_ = raw.Close()
		}
	}()
	transport := &sftpTransport{Conn: raw, ctx: ctx}
	transport.idle.Store(int64(sftpTimeout))
	conn, channels, requests, err := ssh.NewClientConn(transport, address, config)
	if err != nil {
		raw.Close()
		return nil, fmt.Errorf("SSH login to %s failed: %w", address, err)
	}
	transport.idle.Store(int64(time.Minute))
	client := ssh.NewClient(conn, channels, requests)
	files, err := sftp.NewClient(client)
	if err != nil {
		client.Close()
		return nil, fmt.Errorf("the server does not offer SFTP: %w", err)
	}
	success = true
	return &sftpConn{ssh: client, sftp: files, raw: raw, cancel: cancel, stop: stop}, nil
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
	digest  hash.Hash
	written int64
	target  SFTP
	conn    *sftpConn
	file    *sftp.File
	temp    string
	final   string
	err     error
	closed  bool
}

func (w *sftpWriter) Write(data []byte) (int, error) {
	if w.err != nil {
		return 0, w.err
	}
	n, err := w.file.Write(data)
	if n > 0 {
		_, _ = w.digest.Write(data[:n])
		w.written += int64(n)
	}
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
	if w.closed {
		return w.err
	}
	w.closed = true
	defer w.conn.Close()
	closeErr := w.file.Close()
	if w.err == nil {
		w.err = closeErr
	}
	if w.err == nil {
		if _, ok := w.conn.sftp.HasExtension("posix-rename@openssh.com"); ok {
			w.err = w.conn.sftp.PosixRename(w.temp, w.final)
		} else {
			w.err = w.conn.sftp.Rename(w.temp, w.final)
			if w.err != nil {
				// An earlier attempt may have published before its local acknowledgement
				// was persisted. Reuse only a byte-identical existing immutable object.
				if existing, err := w.conn.sftp.Open(w.final); err == nil {
					sum := sha256.New()
					n, readErr := io.Copy(sum, io.LimitReader(existing, w.written+1))
					_ = existing.Close()
					if readErr == nil && n == w.written && bytes.Equal(sum.Sum(nil), w.digest.Sum(nil)) {
						w.err = w.conn.sftp.Remove(w.temp)
					}
				}
			}
		}
	}
	if w.err != nil {
		if err := w.conn.sftp.Remove(w.temp); err != nil && !errors.Is(err, os.ErrNotExist) {
			// Cancellation closes the transfer transport. Clean only our own
			// temporary object over a fresh, independently bounded connection.
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			cleanup, cleanupErr := w.target.connect(ctx)
			if cleanupErr == nil {
				cleanupErr = cleanup.sftp.Remove(w.temp)
				cleanup.Close()
			}
			if cleanupErr != nil && !errors.Is(cleanupErr, os.ErrNotExist) {
				w.err = errors.Join(w.err, fmt.Errorf("SFTP temporary object cleanup pending (%s): %w", w.temp, cleanupErr))
			}
		}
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
	temp := final + ".part-" + uuid.NewString()
	file, err := conn.sftp.OpenFile(temp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY)
	if err != nil {
		conn.Close()
		return nil, fmt.Errorf("cannot write %s on the SFTP server: %w", temp, err)
	}
	return &sftpWriter{digest: sha256.New(), target: t, conn: conn, file: file, temp: temp, final: final}, nil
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

func (t SFTP) ObjectSize(ctx context.Context, name string) (int64, error) {
	file, err := t.file(name)
	if err != nil {
		return 0, err
	}
	conn, err := t.connect(ctx)
	if err != nil {
		return 0, err
	}
	defer conn.Close()
	info, err := conn.sftp.Lstat(file)
	if err != nil {
		return 0, err
	}
	if !info.Mode().IsRegular() {
		return 0, fmt.Errorf("remote object is not a regular file")
	}
	return info.Size(), nil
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
