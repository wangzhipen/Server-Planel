package deployment

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"log"
	"os"
	"path"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/agentsession"
	"github.com/dapenginfo/server-panel-v4/internal/agenttunnel"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

const maxComposeFileSize = 256 << 10
const maxApplicationTransferBytes = int64(20 << 30)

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

// FileTreeReader is the bounded read-only seam used by application backup.
// Callers must derive roots from an application template; it is not a
// general-purpose remote filesystem API.
type FileTreeReader interface {
	List(context.Context, hosts.User, string, string) ([]protocol.FileEntry, error)
	Download(context.Context, hosts.User, string, string, string) (int64, string, error)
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

// Write sends one bounded, server-validated write operation through the
// purpose-bound Agent file channel. It is kept separate from Upload because
// Upload is reserved for deployment-owned payloads.
func (w *AgentFileWorkspace) Write(ctx context.Context, user hosts.User, hostID, remotePath string, data []byte) error {
	// Empty content creates an empty file; the Agent accepts it as such.
	if len(data) > 256<<10 {
		return ErrInvalidManifest
	}
	encoded, err := json.Marshal(data)
	if err != nil {
		return err
	}
	return w.withChannel(ctx, user, hostID, func(channel *agenttunnel.Channel, sessionID string) error {
		var revision string
		request, _ := json.Marshal(protocol.FileRequest{Action: "read", Path: remotePath, Length: 256 << 10})
		if err := channel.Send(protocol.TunnelFrame{Type: "data", SessionID: sessionID, Purpose: string(agentsession.File), Payload: request}); err != nil {
			return err
		}
		for {
			frame, err := channel.Receive(ctx)
			if err != nil {
				return err
			}
			if frame.SessionID != sessionID {
				continue
			}
			if frame.Type == "error" {
				break
			} // create-only write will refuse an existing file
			if frame.Type != "data" {
				continue
			}
			var baseline struct {
				Revision string `json:"revision"`
				Content  string `json:"content"`
				EOF      bool   `json:"eof"`
			}
			if json.Unmarshal(frame.Payload, &baseline) != nil || !baseline.EOF {
				return ErrInvalidManifest
			}
			revision = baseline.Revision
			if revision == "" {
				sum := sha256.Sum256([]byte(baseline.Content))
				revision = hex.EncodeToString(sum[:])
			}
			break
		}
		return sendFileRequest(ctx, channel, sessionID, protocol.FileRequest{Action: "write", Path: remotePath, Data: encoded, ExpectedRevision: revision})
	})
}

// Move is a closed-vocabulary rename operation. Both paths are validated by
// the caller and the Agent resolver before the request reaches the host.
func (w *AgentFileWorkspace) Move(ctx context.Context, user hosts.User, hostID, remotePath, target string) error {
	if strings.TrimSpace(remotePath) == "" || strings.TrimSpace(target) == "" {
		return ErrInvalidManifest
	}
	return w.withChannel(ctx, user, hostID, func(channel *agenttunnel.Channel, sessionID string) error {
		return sendFileRequest(ctx, channel, sessionID, protocol.FileRequest{Action: "move", Path: remotePath, Target: target})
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

// UploadFile streams a server-owned staged application file through the same
// bounded Agent file protocol used by deployment. It is intentionally
// separate from Upload so compose payload limits cannot be bypassed by callers.
func (w *AgentFileWorkspace) UploadFile(ctx context.Context, user hosts.User, hostID, remotePath, source string) error {
	file, err := os.Open(source)
	if err != nil {
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() < 0 || info.Size() > maxApplicationTransferBytes {
		return ErrInvalidManifest
	}
	digest := sha256.New()
	return w.withChannel(ctx, user, hostID, func(channel *agenttunnel.Channel, sessionID string) error {
		if err := sendFileRequest(ctx, channel, sessionID, protocol.FileRequest{Action: "upload.begin", Path: remotePath, Size: info.Size()}); err != nil {
			return err
		}
		buffer := make([]byte, 64*1024)
		var offset, sequence int64
		for {
			n, readErr := file.Read(buffer)
			if n > 0 {
				chunk := append([]byte(nil), buffer[:n]...)
				encoded, marshalErr := json.Marshal(chunk)
				if marshalErr != nil {
					return marshalErr
				}
				_, _ = digest.Write(chunk)
				if sendErr := sendFileRequest(ctx, channel, sessionID, protocol.FileRequest{Action: "upload.chunk", Offset: offset, Sequence: uint64(sequence), Data: encoded}); sendErr != nil {
					return sendErr
				}
				offset += int64(n)
				sequence++
			}
			if errors.Is(readErr, io.EOF) {
				return sendFileRequest(ctx, channel, sessionID, protocol.FileRequest{Action: "upload.finalize", Checksum: hex.EncodeToString(digest.Sum(nil)), Size: offset})
			}
			if readErr != nil {
				return readErr
			}
		}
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
		err := sendFileRequest(ctx, channel, sessionID, protocol.FileRequest{Action: "delete_tree", Path: remotePath})
		// Data cleanup is intentionally idempotent. A previous uninstall may
		// have removed the directory before the request was acknowledged; a
		// retry must still be able to finish the instance state transition.
		if err != nil && err.Error() == "data path does not exist" {
			return nil
		}
		return err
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

func (w *AgentFileWorkspace) List(ctx context.Context, user hosts.User, hostID, remotePath string) ([]protocol.FileEntry, error) {
	var entries []protocol.FileEntry
	err := w.withChannel(ctx, user, hostID, func(channel *agenttunnel.Channel, sessionID string) error {
		payload, err := json.Marshal(protocol.FileRequest{Action: "list", Path: remotePath})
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
				return errors.New("file list failed")
			}
			if frame.Type != "data" || frame.SessionID != sessionID {
				continue
			}
			if json.Unmarshal(frame.Payload, &entries) != nil {
				return ErrExecutorUnavailable
			}
			return nil
		}
	})
	return entries, err
}

func (w *AgentFileWorkspace) Download(ctx context.Context, user hosts.User, hostID, remotePath, destination string) (int64, string, error) {
	return w.download(ctx, user, hostID, remotePath, destination, false)
}

func (w *AgentFileWorkspace) DownloadVerified(ctx context.Context, user hosts.User, hostID, remotePath, destination string) (int64, string, error) {
	return w.download(ctx, user, hostID, remotePath, destination, true)
}

func (w *AgentFileWorkspace) download(ctx context.Context, user hosts.User, hostID, remotePath, destination string, requireDigest bool) (size int64, checksum string, err error) {
	file, err := os.OpenFile(destination, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
	if err != nil {
		return 0, "", err
	}
	defer file.Close()
	transfer := &agentDownload{remotePath: remotePath, file: file, requireDigest: requireDigest, hash: sha256.New()}
	err = transfer.run(ctx, func(segment func(downloadLink) error) error {
		return w.withChannel(ctx, user, hostID, func(channel *agenttunnel.Channel, sessionID string) error {
			return segment(downloadLink{send: channel.Send, receive: channel.Receive, sessionID: sessionID})
		})
	})
	if err != nil {
		return 0, "", err
	}
	if err = file.Sync(); err != nil {
		return 0, "", err
	}
	return transfer.offset, hex.EncodeToString(transfer.hash.Sum(nil)), nil
}

// A dropped Agent connection should not cost what already arrived: the Agent
// reconnects within seconds and sends the rest. These bound how long it may stay
// away without any new data arriving.
var (
	downloadResumeWait   = 3 * time.Second
	downloadResumeBudget = 3 * time.Minute
)

// downloadStopped marks a failure that asking again cannot fix.
type downloadStopped struct{ err error }

func (e downloadStopped) Error() string { return e.err.Error() }
func (e downloadStopped) Unwrap() error { return e.err }

type downloadLink struct {
	send      func(protocol.TunnelFrame) error
	receive   func(context.Context) (protocol.TunnelFrame, error)
	sessionID string
}

type agentDownload struct {
	remotePath    string
	file          *os.File
	requireDigest bool
	hash          hash.Hash
	offset        int64
	source        string // size and time of the source when the download began
}

func (d *agentDownload) run(ctx context.Context, open func(func(downloadLink) error) error) error {
	seen, lastProgress := d.offset, time.Now()
	for {
		err := open(d.segment(ctx))
		if err == nil {
			return nil
		}
		var stopped downloadStopped
		if ctx.Err() != nil || errors.As(err, &stopped) || errors.Is(err, hosts.ErrDenied) || d.offset == 0 {
			return err
		}
		if d.offset > seen {
			seen, lastProgress = d.offset, time.Now()
		}
		if time.Since(lastProgress) > downloadResumeBudget {
			return err
		}
		log.Printf("file download of %s cut at %d bytes, resuming: %v", d.remotePath, d.offset, err)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(downloadResumeWait):
		}
	}
}

func (d *agentDownload) segment(ctx context.Context) func(downloadLink) error {
	return func(link downloadLink) error {
		if err := d.checkSource(ctx, link); err != nil {
			return err
		}
		payload, err := json.Marshal(protocol.FileRequest{Action: "download", Path: d.remotePath, Offset: d.offset, Length: 64 * 1024})
		if err != nil {
			return downloadStopped{err}
		}
		if err := link.send(protocol.TunnelFrame{Type: "data", SessionID: link.sessionID, Purpose: string(agentsession.File), Payload: payload}); err != nil {
			return err
		}
		// The Agent's sequence and final checksum cover this request only.
		part := sha256.New()
		start := d.offset
		var sequence uint64
		for {
			frame, err := receiveDownloadFrame(ctx, link.receive, 5*time.Minute)
			if err != nil {
				return err
			}
			if frame.Type == "error" {
				return downloadStopped{errors.New("file download failed: " + frame.Error)}
			}
			if frame.Type == "closed" {
				return errors.New("file download session closed")
			}
			if frame.Type != "data" || frame.SessionID != link.sessionID {
				continue
			}
			var message struct {
				Action   string          `json:"action"`
				Size     int64           `json:"size"`
				Checksum string          `json:"checksum"`
				Sequence uint64          `json:"sequence"`
				Offset   int64           `json:"offset"`
				Data     json.RawMessage `json:"data"`
			}
			if json.Unmarshal(frame.Payload, &message) != nil {
				return downloadStopped{ErrExecutorUnavailable}
			}
			if message.Action == "download.finalize" {
				if message.Sequence != sequence || ((d.requireDigest || message.Checksum != "") && (message.Size != d.offset-start || message.Checksum != hex.EncodeToString(part.Sum(nil)))) {
					return downloadStopped{errors.New("file download final sequence is invalid")}
				}
				return nil
			}
			if message.Action != "download.chunk" || message.Sequence != sequence || message.Offset != d.offset {
				return downloadStopped{errors.New("file download sequence is invalid")}
			}
			var data []byte
			if json.Unmarshal(message.Data, &data) != nil || len(data) == 0 || len(data) > 64*1024 {
				return downloadStopped{errors.New("file download chunk is invalid")}
			}
			if d.offset+int64(len(data)) > 256<<20 {
				return downloadStopped{errors.New("file download exceeds maximum size")}
			}
			if _, err := d.file.Write(data); err != nil {
				return downloadStopped{err}
			}
			_, _ = d.hash.Write(data)
			_, _ = part.Write(data)
			sequence++
			d.offset += int64(len(data))
		}
	}
}

// checkSource refuses to join two versions of a file: pieces read before and
// after a change would pass every per-request check.
func (d *agentDownload) checkSource(ctx context.Context, link downloadLink) error {
	payload, err := json.Marshal(protocol.FileRequest{Action: "stat", Path: d.remotePath})
	if err != nil {
		return downloadStopped{err}
	}
	if err := link.send(protocol.TunnelFrame{Type: "data", SessionID: link.sessionID, Purpose: string(agentsession.File), Payload: payload}); err != nil {
		return err
	}
	for {
		frame, err := receiveDownloadFrame(ctx, link.receive, 5*time.Minute)
		if err != nil {
			return err
		}
		if frame.Type == "closed" {
			return errors.New("file download session closed")
		}
		if frame.Type == "error" {
			// The download request reports a missing file better on a first try.
			if d.offset == 0 {
				return nil
			}
			return downloadStopped{errors.New("file download source is gone: " + frame.Error)}
		}
		if frame.Type != "data" || frame.SessionID != link.sessionID {
			continue
		}
		var entry protocol.FileEntry
		if json.Unmarshal(frame.Payload, &entry) != nil {
			return downloadStopped{ErrExecutorUnavailable}
		}
		current := fmt.Sprintf("%d %s", entry.Size, entry.ModifiedAt)
		if d.offset > 0 && current != d.source {
			return downloadStopped{errors.New("file download source changed while resuming")}
		}
		d.source = current
		return nil
	}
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

// Each incoming frame has an idle budget; the parent is the aggregate lifetime.
// Closing the child timer after a frame prevents per-chunk timer accumulation.
func receiveDownloadFrame(ctx context.Context, receive func(context.Context) (protocol.TunnelFrame, error), idle time.Duration) (protocol.TunnelFrame, error) {
	step, cancel := context.WithTimeout(ctx, idle)
	defer cancel()
	return receive(step)
}
