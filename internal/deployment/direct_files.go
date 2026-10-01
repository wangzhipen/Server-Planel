package deployment

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/hostconnection"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

var errDirectDeploymentPath = errors.New("direct deployment path is outside its server-owned roots")

type deploymentConnectionModeKey struct{}

func withDeploymentConnectionMode(ctx context.Context, mode string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, deploymentConnectionModeKey{}, strings.ToLower(strings.TrimSpace(mode)))
}

func deploymentConnectionMode(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	mode, _ := ctx.Value(deploymentConnectionModeKey{}).(string)
	return mode
}

// DirectFileWorkspace is the narrow SFTP bridge for trusted, server-rendered
// application payloads on Direct hosts. It has no browser-facing arbitrary
// file API; every path must be below the configured Compose or app-data roots.
type DirectFileWorkspace struct {
	Connections *hostconnection.Manager
	HostKey     ssh.HostKeyCallback
	Roots       []string
}

// HostManagedRoots are private, non-privileged storage locations beneath the
// authenticated SSH user's home. They are derived from that session, never
// supplied by a browser or inferred from a username.
type HostManagedRoots struct {
	Compose      string
	Applications string
}

func (w *DirectFileWorkspace) withClient(ctx context.Context, user hosts.User, hostID string, fn func(*sftp.Client) error) error {
	if w == nil || w.Connections == nil || w.HostKey == nil {
		return ErrExecutorUnavailable
	}
	connection, err := w.Connections.ConnectDirect(ctx, user, hostID, w.HostKey)
	if err != nil {
		return err
	}
	defer connection.Close()
	client, err := connection.OpenSFTP()
	if err != nil {
		return err
	}
	defer client.Close()
	return fn(client)
}

func (w *DirectFileWorkspace) checkedPath(remotePath string, strictChild bool) (string, error) {
	return checkedDirectPath(remotePath, strictChild, w.Roots)
}

func checkedDirectPath(remotePath string, strictChild bool, roots []string) (string, error) {
	remotePath = strings.TrimSpace(remotePath)
	if remotePath == "" || !path.IsAbs(remotePath) || strings.ContainsRune(remotePath, '\x00') {
		return "", errDirectDeploymentPath
	}
	for _, segment := range strings.Split(strings.ReplaceAll(remotePath, "\\", "/"), "/") {
		if segment == ".." {
			return "", errDirectDeploymentPath
		}
	}
	candidate := path.Clean(remotePath)
	for _, configuredRoot := range roots {
		root := path.Clean(strings.TrimSpace(configuredRoot))
		if root == "." || !path.IsAbs(root) || root == "/" || !pathWithin(root, candidate) {
			continue
		}
		if strictChild && candidate == root {
			continue
		}
		return candidate, nil
	}
	return "", errDirectDeploymentPath
}

func managedRootsFromSFTP(client *sftp.Client) (HostManagedRoots, error) {
	if client == nil {
		return HostManagedRoots{}, ErrExecutorUnavailable
	}
	home, err := client.Getwd()
	if err != nil {
		return HostManagedRoots{}, err
	}
	roots, err := managedRootsFromHome(home)
	if err != nil {
		return HostManagedRoots{}, errDirectDeploymentPath
	}
	home = path.Dir(path.Dir(path.Dir(path.Dir(roots.Compose))))
	info, err := client.Lstat(home)
	if err != nil {
		return HostManagedRoots{}, err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return HostManagedRoots{}, errDirectDeploymentPath
	}
	if err := checkNoSymlink(client, home); err != nil {
		return HostManagedRoots{}, err
	}
	return roots, nil
}

func managedRootsFromHome(home string) (HostManagedRoots, error) {
	home = strings.TrimSpace(strings.ReplaceAll(home, "\\", "/"))
	for _, segment := range strings.Split(home, "/") {
		if segment == ".." {
			return HostManagedRoots{}, errDirectDeploymentPath
		}
	}
	home = path.Clean(home)
	if !path.IsAbs(home) || home == "/" {
		return HostManagedRoots{}, errDirectDeploymentPath
	}
	base := path.Join(home, ".local", "share", "server-panel")
	return HostManagedRoots{Compose: path.Join(base, "compose"), Applications: path.Join(base, "apps")}, nil
}

func (w *DirectFileWorkspace) ManagedRoots(ctx context.Context, user hosts.User, hostID string) (roots HostManagedRoots, err error) {
	err = w.withClient(ctx, user, hostID, func(client *sftp.Client) error {
		var rootErr error
		roots, rootErr = managedRootsFromSFTP(client)
		return rootErr
	})
	return roots, err
}

func (w *DirectFileWorkspace) checkedPathForClient(client *sftp.Client, remotePath string, strictChild bool) (string, error) {
	if candidate, err := checkedDirectPath(remotePath, strictChild, w.Roots); err == nil {
		return candidate, nil
	}
	managed, err := managedRootsFromSFTP(client)
	if err != nil {
		return "", err
	}
	return checkedDirectPath(remotePath, strictChild, append(append([]string(nil), w.Roots...), managed.Compose, managed.Applications))
}

// checkNoSymlink walks every existing component from / to the candidate.
// SFTP has no openat-style API; rejecting symlink components before every
// operation prevents the ordinary path-traversal and symlink-escape cases.
func checkNoSymlink(client *sftp.Client, candidate string) error {
	current := "/"
	segments := strings.Split(strings.TrimPrefix(path.Clean(candidate), "/"), "/")
	for index, segment := range segments {
		if segment == "" {
			continue
		}
		current = path.Join(current, segment)
		info, err := client.Lstat(current)
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 || (index < len(segments)-1 && !info.IsDir()) {
			return errDirectDeploymentPath
		}
	}
	return nil
}

func (w *DirectFileWorkspace) Mkdir(ctx context.Context, user hosts.User, hostID, remotePath string) error {
	return w.withClient(ctx, user, hostID, func(client *sftp.Client) error {
		candidate, err := w.checkedPathForClient(client, remotePath, false)
		if err != nil {
			return err
		}
		if err := checkNoSymlink(client, candidate); err != nil {
			return err
		}
		if err := client.MkdirAll(candidate); err != nil {
			return err
		}
		return checkNoSymlink(client, candidate)
	})
}

func (w *DirectFileWorkspace) Upload(ctx context.Context, user hosts.User, hostID, remotePath string, data []byte) error {
	if len(data) == 0 || len(data) > maxComposeFileSize {
		return ErrInvalidManifest
	}
	return w.withClient(ctx, user, hostID, func(client *sftp.Client) error {
		candidate, err := w.checkedPathForClient(client, remotePath, true)
		if err != nil {
			return err
		}
		if err := checkNoSymlink(client, path.Dir(candidate)); err != nil {
			return err
		}
		if _, err := client.Lstat(candidate); err == nil {
			return ErrDeploymentTargetExists
		} else if !os.IsNotExist(err) {
			return err
		}
		var suffix [12]byte
		if _, err := rand.Read(suffix[:]); err != nil {
			return err
		}
		temporary := path.Join(path.Dir(candidate), ".panel-compose-"+hex.EncodeToString(suffix[:])+".tmp")
		file, err := client.OpenFile(temporary, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
		if err != nil {
			return err
		}
		writeErr := error(nil)
		if _, writeErr = file.Write(data); writeErr == nil {
			writeErr = file.Chmod(0o600)
		}
		closeErr := file.Close()
		if writeErr != nil || closeErr != nil {
			_ = client.Remove(temporary)
			return errors.Join(writeErr, closeErr)
		}
		if err := checkNoSymlink(client, path.Dir(candidate)); err != nil {
			_ = client.Remove(temporary)
			return err
		}
		if err := client.Rename(temporary, candidate); err != nil {
			_ = client.Remove(temporary)
			return err
		}
		return nil
	})
}

func (w *DirectFileWorkspace) Remove(ctx context.Context, user hosts.User, hostID, workspace, composeFile string) error {
	return w.withClient(ctx, user, hostID, func(client *sftp.Client) error {
		var err error
		workspace, err = w.checkedPathForClient(client, workspace, true)
		if err != nil {
			return err
		}
		composeFile, err = w.checkedPathForClient(client, composeFile, true)
		if err != nil || path.Dir(composeFile) != workspace {
			return errDirectDeploymentPath
		}
		if err := checkNoSymlink(client, workspace); err != nil {
			return err
		}
		if err := removeRegularFile(client, composeFile); err != nil {
			return err
		}
		return removeEmptyDirectory(client, workspace)
	})
}

func (w *DirectFileWorkspace) Exists(ctx context.Context, user hosts.User, hostID, remotePath string) (bool, error) {
	var exists bool
	err := w.withClient(ctx, user, hostID, func(client *sftp.Client) error {
		candidate, err := w.checkedPathForClient(client, remotePath, false)
		if err != nil {
			return err
		}
		if err := checkNoSymlink(client, candidate); err != nil {
			return err
		}
		_, statErr := client.Lstat(candidate)
		if os.IsNotExist(statErr) {
			return nil
		}
		if statErr != nil {
			return statErr
		}
		exists = true
		return nil
	})
	return exists, err
}

func (w *DirectFileWorkspace) RemoveFile(ctx context.Context, user hosts.User, hostID, remotePath string) error {
	return w.withClient(ctx, user, hostID, func(client *sftp.Client) error {
		candidate, err := w.checkedPathForClient(client, remotePath, true)
		if err != nil {
			return err
		}
		if err := checkNoSymlink(client, path.Dir(candidate)); err != nil {
			return err
		}
		return removeRegularFile(client, candidate)
	})
}

func removeRegularFile(client *sftp.Client, candidate string) error {
	info, err := client.Lstat(candidate)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errDirectDeploymentPath
	}
	return client.Remove(candidate)
}

func (w *DirectFileWorkspace) RemoveDirectory(ctx context.Context, user hosts.User, hostID, remotePath string) error {
	return w.withClient(ctx, user, hostID, func(client *sftp.Client) error {
		candidate, err := w.checkedPathForClient(client, remotePath, true)
		if err != nil {
			return err
		}
		if err := checkNoSymlink(client, path.Dir(candidate)); err != nil {
			return err
		}
		return removeEmptyDirectory(client, candidate)
	})
}

func removeEmptyDirectory(client *sftp.Client, candidate string) error {
	info, err := client.Lstat(candidate)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errDirectDeploymentPath
	}
	return client.RemoveDirectory(candidate)
}

func (w *DirectFileWorkspace) RemoveTree(ctx context.Context, user hosts.User, hostID, remotePath string) error {
	return w.withClient(ctx, user, hostID, func(client *sftp.Client) error {
		candidate, err := w.checkedPathForClient(client, remotePath, true)
		if err != nil {
			return err
		}
		if err := checkNoSymlink(client, path.Dir(candidate)); err != nil {
			return err
		}
		count := 0
		return removeRemoteTree(client, candidate, 0, &count)
	})
}

func removeRemoteTree(client *sftp.Client, candidate string, depth int, count *int) error {
	if depth > 64 {
		return fmt.Errorf("application data tree exceeds maximum depth")
	}
	(*count)++
	if *count > 100000 {
		return fmt.Errorf("application data tree exceeds maximum entry count")
	}
	info, err := client.Lstat(candidate)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return client.Remove(candidate)
	}
	entries, err := client.ReadDir(candidate)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.Name() == "." || entry.Name() == ".." {
			continue
		}
		if err := removeRemoteTree(client, path.Join(candidate, entry.Name()), depth+1, count); err != nil {
			return err
		}
	}
	return client.RemoveDirectory(candidate)
}

// RoutedFileWorkspace is the only transport switch for deployment-owned file
// paths. Host ownership and access mode are resolved from the server-side Host
// record; callers cannot select a transport or provide credentials.
type RoutedFileWorkspace struct {
	Hosts interface {
		AuthorizeHost(hosts.User, string) (hosts.Host, error)
	}
	Agent  *AgentFileWorkspace
	Direct *DirectFileWorkspace
}

func (w *RoutedFileWorkspace) ManagedRoots(ctx context.Context, user hosts.User, hostID string) (HostManagedRoots, error) {
	selected, err := w.selectWorkspace(ctx, user, hostID)
	if err != nil {
		return HostManagedRoots{}, err
	}
	if direct, ok := selected.(*DirectFileWorkspace); ok {
		return direct.ManagedRoots(ctx, user, hostID)
	}
	return HostManagedRoots{}, nil
}

func (w *RoutedFileWorkspace) selectWorkspace(ctx context.Context, user hosts.User, hostID string) (FileWorkspace, error) {
	if w == nil || w.Hosts == nil {
		return nil, ErrExecutorUnavailable
	}
	host, err := w.Hosts.AuthorizeHost(user, hostID)
	if err != nil {
		return nil, hosts.ErrDenied
	}
	if expected := deploymentConnectionMode(ctx); expected != "" && !strings.EqualFold(expected, strings.TrimSpace(host.ConnectionMode)) {
		return nil, ErrConnectionModeChanged
	}
	switch strings.ToLower(strings.TrimSpace(host.ConnectionMode)) {
	case "agent":
		if w.Agent != nil {
			return w.Agent, nil
		}
	case "direct":
		if w.Direct != nil {
			return w.Direct, nil
		}
	}
	return nil, ErrExecutorUnavailable
}

func (w *RoutedFileWorkspace) Mkdir(ctx context.Context, user hosts.User, hostID, remotePath string) error {
	selected, err := w.selectWorkspace(ctx, user, hostID)
	if err != nil {
		return err
	}
	return selected.Mkdir(ctx, user, hostID, remotePath)
}

func (w *RoutedFileWorkspace) Upload(ctx context.Context, user hosts.User, hostID, remotePath string, data []byte) error {
	selected, err := w.selectWorkspace(ctx, user, hostID)
	if err != nil {
		return err
	}
	return selected.Upload(ctx, user, hostID, remotePath, data)
}

func (w *RoutedFileWorkspace) Remove(ctx context.Context, user hosts.User, hostID, workspace, composeFile string) error {
	selected, err := w.selectWorkspace(ctx, user, hostID)
	if err != nil {
		return err
	}
	return selected.Remove(ctx, user, hostID, workspace, composeFile)
}

func (w *RoutedFileWorkspace) Exists(ctx context.Context, user hosts.User, hostID, remotePath string) (bool, error) {
	selected, err := w.selectWorkspace(ctx, user, hostID)
	if err != nil {
		return false, err
	}
	reader, ok := selected.(FileStateReader)
	if !ok {
		return false, ErrRollbackStateUnknown
	}
	return reader.Exists(ctx, user, hostID, remotePath)
}

func (w *RoutedFileWorkspace) RemoveFile(ctx context.Context, user hosts.User, hostID, remotePath string) error {
	selected, err := w.selectWorkspace(ctx, user, hostID)
	if err != nil {
		return err
	}
	remover, ok := selected.(FileOnlyRemover)
	if !ok {
		return ErrExecutorUnavailable
	}
	return remover.RemoveFile(ctx, user, hostID, remotePath)
}

func (w *RoutedFileWorkspace) RemoveDirectory(ctx context.Context, user hosts.User, hostID, remotePath string) error {
	selected, err := w.selectWorkspace(ctx, user, hostID)
	if err != nil {
		return err
	}
	remover, ok := selected.(DirectoryOnlyRemover)
	if !ok {
		return ErrExecutorUnavailable
	}
	return remover.RemoveDirectory(ctx, user, hostID, remotePath)
}

func (w *RoutedFileWorkspace) RemoveTree(ctx context.Context, user hosts.User, hostID, remotePath string) error {
	selected, err := w.selectWorkspace(ctx, user, hostID)
	if err != nil {
		return err
	}
	remover, ok := selected.(DataTreeRemover)
	if !ok {
		return ErrExecutorUnavailable
	}
	return remover.RemoveTree(ctx, user, hostID, remotePath)
}
