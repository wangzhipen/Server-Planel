package deployment

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"path"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/agentsession"
	"github.com/dapenginfo/server-panel-v4/internal/agenttunnel"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

const maxComposeFileSize = 256 << 10

// composeWorkspacePath derives every remote path from a fixed compose root
// and a validated task identifier. The result is intentionally POSIX based:
// deployments target Linux Agents even when the Panel runs on Windows.
func composeWorkspacePath(root, taskID, fileName string) (string, string, error) {
	root = path.Clean(strings.TrimSpace(root))
	taskID = strings.TrimSpace(taskID)
	fileName = strings.TrimSpace(fileName)
	if root == "." || !path.IsAbs(root) || !safeDeploymentIdentifier(taskID) || fileName == "" || path.Base(fileName) != fileName || strings.Contains(fileName, "..") {
		return "", "", ErrInvalidManifest
	}
	workspace := path.Join(root, "deployments", taskID)
	composeFile := path.Join(workspace, fileName)
	if !pathWithin(root, workspace) || !pathWithin(workspace, composeFile) {
		return "", "", ErrInvalidManifest
	}
	return workspace, composeFile, nil
}

func safeDeploymentIdentifier(value string) bool {
	if value == "" || len(value) > 128 {
		return false
	}
	for _, char := range value {
		if !(char == '-' || char == '_' || char == '.' || char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' || char >= '0' && char <= '9') {
			return false
		}
	}
	return true
}

func pathWithin(root, candidate string) bool {
	root, candidate = path.Clean(root), path.Clean(candidate)
	return candidate == root || strings.HasPrefix(candidate, root+"/")
}

// ComposeFile returns the embedded declarative payload for a built-in
// deployment. External input never becomes executable Compose content.
func ComposeFile(manifestID string) ([]byte, error) {
	manifest, ok := Find(strings.TrimSpace(manifestID))
	if !ok || manifest.Install.Mode != "docker-compose" {
		return nil, ErrInvalidManifest
	}
	fileName := path.Base(strings.TrimSpace(manifest.Install.ComposeFile))
	if fileName == "." || fileName == "/" || strings.Contains(fileName, "..") {
		return nil, ErrInvalidManifest
	}
	directory, err := manifestDirectory(manifest.ID)
	if err != nil {
		return nil, err
	}
	data, err := manifestFS.ReadFile(path.Join(directory, fileName))
	if err != nil || len(data) == 0 || len(data) > maxComposeFileSize {
		return nil, ErrInvalidManifest
	}
	return append([]byte(nil), data...), nil
}

func manifestDirectory(manifestID string) (string, error) {
	paths, err := fs.Glob(manifestFS, "manifests/*/deployment.yaml")
	if err != nil {
		return "", ErrInvalidManifest
	}
	for _, candidate := range paths {
		data, readErr := manifestFS.ReadFile(candidate)
		if readErr != nil {
			continue
		}
		item, parseErr := ParseManifest(data)
		if parseErr == nil && item.ID == manifestID {
			return path.Dir(candidate), nil
		}
	}
	return "", ErrInvalidManifest
}

// FileWorkspace is the narrow Agent file seam used to stage a declarative
// Compose file. It deliberately has no arbitrary command or path API.
type FileWorkspace interface {
	Mkdir(context.Context, hosts.User, string, string) error
	Upload(context.Context, hosts.User, string, string, []byte) error
	Remove(context.Context, hosts.User, string, string, string) error
}

// FileStateReader is an optional read-only capability used to capture
// pre-state. It is separate from FileWorkspace so existing injected file
// implementations remain compatible.
type FileStateReader interface {
	Exists(context.Context, hosts.User, string, string) (bool, error)
}

// FileOnlyRemover deletes one task-created file without removing its parent
// directory. It is required when the deployment reuses a pre-existing
// workspace; the broader Remove operation is reserved for new workspaces.
type FileOnlyRemover interface {
	RemoveFile(context.Context, hosts.User, string, string) error
}

// DirectoryOnlyRemover is used when a rollback retry already completed the
// file-removal step and must only remove the now-empty task workspace.
type DirectoryOnlyRemover interface {
	RemoveDirectory(context.Context, hosts.User, string, string) error
}

// DataTreeRemover is intentionally separate from task-workspace cleanup. It
// is only implemented by the application-owned data path adapter and is never
// used for the Deployment Engine's rollback workspace.
type DataTreeRemover interface {
	RemoveTree(context.Context, hosts.User, string, string) error
}

// AgentFileWorkspace implements FileWorkspace over the existing purpose-bound
// file tunnel. It is used only with server-derived paths.
type AgentFileWorkspace struct {
	Sessions *agentsession.Manager
	Tunnel   *agenttunnel.Manager
}

func (w *AgentFileWorkspace) withChannel(ctx context.Context, user hosts.User, hostID string, fn func(*agenttunnel.Channel, string) error) error {
	if w == nil || w.Sessions == nil || w.Tunnel == nil {
		return ErrExecutorUnavailable
	}
	session, err := w.Sessions.Open(ctx, user, hostID, agentsession.File)
	if err != nil {
		return err
	}
	defer w.Sessions.Close(session.ID)
	channel, err := w.Tunnel.Open(session)
	if err != nil {
		return err
	}
	defer w.Tunnel.Close(session.ID)
	return fn(channel, session.ID)
}

func (w *AgentFileWorkspace) Mkdir(ctx context.Context, user hosts.User, hostID, remotePath string) error {
	return w.withChannel(ctx, user, hostID, func(channel *agenttunnel.Channel, sessionID string) error {
		if err := sendFileRequest(ctx, channel, sessionID, protocol.FileRequest{Action: "mkdir", Path: remotePath}); err != nil {
			return err
		}
		return nil
	})
}

func (w *AgentFileWorkspace) Upload(ctx context.Context, user hosts.User, hostID, remotePath string, data []byte) error {
	if len(data) == 0 || len(data) > maxComposeFileSize {
		return ErrInvalidManifest
	}
	digest := sha256.Sum256(data)
	checksum := hex.EncodeToString(digest[:])
	return w.withChannel(ctx, user, hostID, func(channel *agenttunnel.Channel, sessionID string) error {
		if err := sendFileRequest(ctx, channel, sessionID, protocol.FileRequest{Action: "upload.begin", Path: remotePath, Size: int64(len(data))}); err != nil {
			return err
		}
		for offset, sequence := 0, uint64(0); offset < len(data); sequence++ {
			end := offset + 64*1024
			if end > len(data) {
				end = len(data)
			}
			chunk, marshalErr := json.Marshal(data[offset:end])
			if marshalErr != nil {
				return marshalErr
			}
			if err := sendFileRequest(ctx, channel, sessionID, protocol.FileRequest{Action: "upload.chunk", Offset: int64(offset), Sequence: sequence, Data: chunk}); err != nil {
				return err
			}
			offset = end
		}
		return sendFileRequest(ctx, channel, sessionID, protocol.FileRequest{Action: "upload.finalize", Checksum: checksum, Size: int64(len(data))})
	})
}

func (w *AgentFileWorkspace) Remove(ctx context.Context, user hosts.User, hostID, workspace, composeFile string) error {
	return w.withChannel(ctx, user, hostID, func(channel *agenttunnel.Channel, sessionID string) error {
		if err := sendFileRequest(ctx, channel, sessionID, protocol.FileRequest{Action: "delete", Path: composeFile}); err != nil {
			return err
		}
		return sendFileRequest(ctx, channel, sessionID, protocol.FileRequest{Action: "rmdir", Path: workspace})
	})
}

// RemoveDirectory retries only the directory operation. A rollback retry may
// reach this point after Remove already deleted the compose file; repeating
// that file deletion would incorrectly turn an otherwise safe retry into a
// failure.
func (w *AgentFileWorkspace) RemoveDirectory(ctx context.Context, user hosts.User, hostID, workspace string) error {
	return w.withChannel(ctx, user, hostID, func(channel *agenttunnel.Channel, sessionID string) error {
		return sendFileRequest(ctx, channel, sessionID, protocol.FileRequest{Action: "rmdir", Path: workspace})
	})
}

func (w *AgentFileWorkspace) RemoveFile(ctx context.Context, user hosts.User, hostID, remotePath string) error {
	return w.withChannel(ctx, user, hostID, func(channel *agenttunnel.Channel, sessionID string) error {
		return sendFileRequest(ctx, channel, sessionID, protocol.FileRequest{Action: "delete", Path: remotePath})
	})
}

func (w *AgentFileWorkspace) RemoveTree(ctx context.Context, user hosts.User, hostID, remotePath string) error {
	return w.withChannel(ctx, user, hostID, func(channel *agenttunnel.Channel, sessionID string) error {
		return sendFileRequest(ctx, channel, sessionID, protocol.FileRequest{Action: "delete_tree", Path: remotePath})
	})
}

func (w *AgentFileWorkspace) Exists(ctx context.Context, user hosts.User, hostID, remotePath string) (bool, error) {
	exists := false
	err := w.withChannel(ctx, user, hostID, func(channel *agenttunnel.Channel, sessionID string) error {
		payload, err := json.Marshal(protocol.FileRequest{Action: "stat", Path: remotePath})
		if err != nil {
			return err
		}
		if err = channel.Send(protocol.TunnelFrame{Type: "data", SessionID: sessionID, Purpose: string(agentsession.File), Payload: payload}); err != nil {
			return err
		}
		for {
			frame, receiveErr := channel.Receive(ctx)
			if receiveErr != nil {
				return receiveErr
			}
			if frame.Type == "error" {
				if frame.Error == "file stat failed" {
					return nil
				}
				return errors.New(frame.Error)
			}
			if frame.Type != "data" || frame.SessionID != sessionID {
				continue
			}
			var entry protocol.FileEntry
			if err := json.Unmarshal(frame.Payload, &entry); err != nil {
				return ErrExecutorUnavailable
			}
			exists = true
			return nil
		}
	})
	return exists, err
}

func sendFileRequest(ctx context.Context, channel *agenttunnel.Channel, sessionID string, request protocol.FileRequest) error {
	payload, err := json.Marshal(request)
	if err != nil {
		return err
	}
	if err := channel.Send(protocol.TunnelFrame{Type: "data", SessionID: sessionID, Purpose: string(agentsession.File), Payload: payload}); err != nil {
		return err
	}
	for {
		frame, receiveErr := channel.Receive(ctx)
		if receiveErr != nil {
			return receiveErr
		}
		if frame.Type == "error" {
			return errors.New(frame.Error)
		}
		if frame.Type != "data" || frame.SessionID != sessionID {
			continue
		}
		var result struct {
			Error   string `json:"error"`
			Success *bool  `json:"success"`
		}
		if json.Unmarshal(frame.Payload, &result) != nil {
			return ErrExecutorUnavailable
		}
		if result.Error != "" {
			return errors.New(result.Error)
		}
		return nil
	}
}
