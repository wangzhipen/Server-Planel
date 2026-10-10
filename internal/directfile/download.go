package directfile

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// Download uses the same authorized connection and canonical SFTP roots as
// the browser file session. It never switches an Agent host to Direct SSH.
func (h *Handler) Download(ctx context.Context, actor hosts.User, hostID, remotePath, destination string) (int64, string, error) {
	if h.HostConnections == nil {
		return 0, "", errors.New("host connection service unavailable")
	}
	connection, err := h.HostConnections.ConnectDirect(ctx, actor, hostID, h.HostKey)
	if err != nil {
		return 0, "", err
	}
	defer connection.Close()
	stop := context.AfterFunc(ctx, func() { _ = connection.Close() })
	defer stop()
	client, err := connection.OpenSFTP()
	if err != nil {
		return 0, "", err
	}
	defer client.Close()
	roots, err := resolveRoots(client, h.rootsForHost(hostID))
	if err != nil || len(roots) == 0 {
		return 0, "", errPathDenied
	}
	s := &session{client: client, roots: roots}
	value, err := s.resolve(remotePath, false)
	if err != nil {
		return 0, "", err
	}
	source, err := client.Open(value)
	if err != nil {
		return 0, "", err
	}
	defer source.Close()
	info, err := source.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxTransferBytes {
		return 0, "", errDownloadTooLarge
	}
	file, err := os.OpenFile(destination, os.O_WRONLY|os.O_TRUNC, 0600)
	if err != nil {
		return 0, "", err
	}
	defer file.Close()
	hash := sha256.New()
	size, err := io.CopyBuffer(io.MultiWriter(file, hash), io.LimitReader(source, maxTransferBytes+1), make([]byte, 64<<10))
	if err != nil {
		return 0, "", err
	}
	after, statErr := source.Stat()
	if statErr != nil || size != info.Size() || after.Size() != info.Size() || !after.ModTime().Equal(info.ModTime()) {
		return 0, "", errors.New("download source changed")
	}
	if err = file.Sync(); err != nil {
		return 0, "", err
	}
	return size, hex.EncodeToString(hash.Sum(nil)), nil
}
