package backupcenter

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/remote"
	"golang.org/x/crypto/ssh"
)

// ErrRemoteFilesUnsupported is returned for Agent hosts: directory backups are
// streamed over the host's Direct SSH channel only.
var ErrRemoteFilesUnsupported = errors.New("directory backup requires a Direct SSH host")

const remoteFilesBackupTimeout = 30 * time.Minute

// FilesExecutor backs up a directory or file that lives on a managed host.
type FilesExecutor interface {
	Preflight(context.Context, hosts.User, Source) (map[string]string, error)
	Backup(context.Context, hosts.User, Source, string) (DatabaseBackupResult, error)
}

// RemoteFilesExecutor streams `tar -czf -` over Direct SSH into the artifact
// store. Sources are limited to the server-owned roots that also bound the
// file manager (PANEL_V4_DIRECT_ALLOWED_ROOTS), so a backup can never read
// more of a host than an operator could browse.
type RemoteFilesExecutor struct {
	Hosts   *hosts.AccessResolver
	Direct  *remote.DirectResolver
	SSH     *remote.SSHClient
	HostKey ssh.HostKeyCallback
	Roots   map[string][]string
}

// remoteFilesSource reports whether a files source targets a managed host
// rather than the panel's own filesystem.
func remoteFilesSource(source Source) bool {
	return source.Kind == SourceFiles && strings.TrimSpace(source.HostID) != ""
}

func (e *RemoteFilesExecutor) allowedRoots(hostID string) []string {
	if e == nil {
		return nil
	}
	if roots, ok := e.Roots[hostID]; ok && len(roots) > 0 {
		return roots
	}
	return e.Roots["*"]
}

// remotePath validates the requested path against the host's allowed roots
// using purely lexical rules; the remote side then confirms it exists.
func (e *RemoteFilesExecutor) remotePath(source Source) (string, error) {
	raw := strings.TrimSpace(source.Path)
	if raw == "" || !strings.HasPrefix(raw, "/") || strings.ContainsAny(raw, "\x00\n\r") {
		return "", ErrInvalid
	}
	for _, segment := range strings.Split(raw, "/") {
		if segment == ".." {
			return "", ErrInvalid
		}
	}
	clean := path.Clean(raw)
	roots := e.allowedRoots(source.HostID)
	if len(roots) == 0 {
		return "", fmt.Errorf("%w: no allowed directories are configured for this host (PANEL_V4_DIRECT_ALLOWED_ROOTS)", ErrInvalid)
	}
	for _, root := range roots {
		root = path.Clean(strings.TrimSpace(root))
		if root == "/" || clean == root || strings.HasPrefix(clean, root+"/") {
			return clean, nil
		}
	}
	return "", fmt.Errorf("%w: path is outside the host's allowed directories", ErrInvalid)
}

func (e *RemoteFilesExecutor) connect(ctx context.Context, actor hosts.User, hostID string) (*remote.SSHConnection, error) {
	if e == nil || e.Hosts == nil || e.Direct == nil || e.SSH == nil || e.HostKey == nil {
		return nil, ErrUnavailable
	}
	host, err := e.Hosts.AuthorizeHost(actor, hostID)
	if err != nil {
		return nil, ErrRestoreNotAllowed
	}
	if host.ConnectionMode != "direct" {
		return nil, ErrRemoteFilesUnsupported
	}
	connection, err := e.Direct.Resolve(ctx, actor, hostID)
	if err != nil {
		return nil, err
	}
	return e.SSH.Connect(ctx, connection, e.HostKey)
}

func (e *RemoteFilesExecutor) Preflight(ctx context.Context, actor hosts.User, source Source) (map[string]string, error) {
	target, err := e.remotePath(source)
	if err != nil {
		return nil, err
	}
	client, err := e.connect(ctx, actor, source.HostID)
	if err != nil {
		return nil, err
	}
	defer client.Close()
	output, err := client.Run(ctx, "LC_ALL=C; if [ -e "+shellQuote(target)+" ]; then du -sk -- "+shellQuote(target)+" 2>/dev/null | cut -f1; else echo missing; fi")
	if err != nil {
		return nil, err
	}
	value := strings.TrimSpace(output)
	if value == "missing" || value == "" {
		return nil, fmt.Errorf("%w: path does not exist on the host", ErrInvalid)
	}
	return map[string]string{"detail": "远程路径可读取，约 " + value + " KiB（压缩前）"}, nil
}

func (e *RemoteFilesExecutor) Backup(ctx context.Context, actor hosts.User, source Source, destination string) (result DatabaseBackupResult, err error) {
	target, err := e.remotePath(source)
	if err != nil {
		return result, err
	}
	client, err := e.connect(ctx, actor, source.HostID)
	if err != nil {
		return result, err
	}
	defer client.Close()
	file, err := os.OpenFile(destination, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return result, err
	}
	hash := sha256.New()
	counter := &countingWriter{}
	writeErr := client.RunToWriter(ctx, "LC_ALL=C tar -czf - -C "+shellQuote(path.Dir(target))+" -- "+shellQuote(path.Base(target)), io.MultiWriter(file, hash, counter), remoteFilesBackupTimeout)
	closeErr := file.Close()
	if writeErr != nil || closeErr != nil {
		_ = os.Remove(destination)
		return result, errors.Join(writeErr, closeErr)
	}
	if counter.n == 0 {
		_ = os.Remove(destination)
		return result, fmt.Errorf("%w: remote archive is empty", ErrInvalid)
	}
	return DatabaseBackupResult{
		Size:     counter.n,
		Checksum: hex.EncodeToString(hash.Sum(nil)),
		Format:   "tar.gz",
		Metadata: map[string]string{"remotePath": target, "transport": "direct-ssh"},
	}, nil
}

type countingWriter struct{ n int64 }

func (w *countingWriter) Write(p []byte) (int, error) {
	w.n += int64(len(p))
	return len(p), nil
}
