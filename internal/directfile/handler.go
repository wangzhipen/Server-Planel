// Package directfile exposes the deliberately bounded Direct-host SFTP file
// protocol. Browser requests are bound to the authenticated selected Host and
// every remote path is resolved below a server-configured root.
package directfile

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/fileaccess"
	"github.com/dapenginfo/server-panel-v4/internal/hostconnection"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/remote"
	"github.com/gorilla/websocket"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

const (
	sessionCookie    = "panel_v4_session"
	maxChunkBytes    = 64 * 1024
	maxMessageBytes  = 384 * 1024 // bounded 256 KiB text plus Base64/JSON envelope
	maxTransferBytes = 256 << 20
)

var (
	errPathDenied       = errors.New("file path is denied")
	errFileAction       = errors.New("file operation is unsupported")
	errUploadTooLarge   = errors.New("upload exceeds maximum size")
	errDownloadTooLarge = errors.New("download exceeds maximum size")
)

// Handler keeps Direct SFTP separate from Agent tunnels while applying the
// same HostAccess and server-side credential boundaries. Roots are supplied
// from Panel configuration, never from a browser or host record.
type Handler struct {
	Auth            *auth.Service
	HostConnections *hostconnection.Manager
	Direct          *remote.DirectResolver
	SSH             remote.Connector
	HostKey         ssh.HostKeyCallback
	Roots           map[string][]string
	RootProvider    RootProvider
	Audit           audit.Recorder
	// Levels answers host permission levels; requests naming a sensitive
	// path need manage (fileaccess.Sensitive). Without it only
	// administrators may name one.
	Levels hosts.LevelChecker
}

// RootProvider supplies a server-owned, host-specific policy for managed
// hosts whose roots are derived from durable product state. The bool marks a
// recognized host even when its policy is unavailable, preventing a wildcard
// fallback from widening that host's access.
type RootProvider interface {
	RootsForHost(hostID string) (roots []string, managed bool)
}

// Available reports whether this Direct host has at least one server-side
// configured root. It is used only to select the UI transport; ServeHTTP
// repeats the same check before accepting a WebSocket upgrade.
func (h *Handler) Available(hostID string) bool {
	return len(h.rootsForHost(hostID)) > 0
}

func (h *Handler) rootsForHost(hostID string) []string {
	if h == nil {
		return nil
	}
	// Product-managed VM Hosts have a stricter durable policy than generic
	// administrator-configured roots. Resolve them first so an exact-host or
	// wildcard Direct Files setting cannot expose VM paths outside the guest
	// user's home directory (or make a not-ready guest appear available).
	if h.RootProvider != nil {
		if roots, managed := h.RootProvider.RootsForHost(hostID); managed {
			return normalizedRoots(roots)
		}
	}
	if roots, configured := h.Roots[hostID]; configured {
		return normalizedRoots(roots)
	}
	return normalizedRoots(h.Roots["*"])
}

type browserMessage struct {
	Type    string               `json:"type"`
	Request protocol.FileRequest `json:"request"`
}

type upload struct {
	final, temporary string
	file             *sftp.File
	hash             hashWriter
	size, written    int64
	nextSequence     uint64
}

type hashWriter interface {
	Write([]byte) (int, error)
	Sum([]byte) []byte
}

type session struct {
	client    *sftp.Client
	roots     []string
	hostID    string
	canManage func() bool
	upload    *upload
}

var (
	directEditLocksMu sync.Mutex
	directEditLocks   = map[string]*sync.Mutex{}
)

func directEditLock(hostID, target string) *sync.Mutex {
	key := hostID + "\x00" + path.Clean(target)
	directEditLocksMu.Lock()
	defer directEditLocksMu.Unlock()
	if len(directEditLocks) > 4096 {
		directEditLocks = map[string]*sync.Mutex{}
	}
	mu := directEditLocks[key]
	if mu == nil {
		mu = &sync.Mutex{}
		directEditLocks[key] = mu
	}
	return mu
}

func (h *Handler) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet || h == nil || h.Auth == nil || h.Direct == nil || h.SSH == nil || h.HostKey == nil {
		writer.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	cookie, err := request.Cookie(sessionCookie)
	if err != nil {
		directFailureLog("cookie", "")
		http.Error(writer, "authentication is required", http.StatusUnauthorized)
		return
	}
	user, err := h.Auth.CurrentUser(request.Context(), cookie.Value)
	if err != nil {
		directFailureLog("authentication", "")
		http.Error(writer, "authentication is required", http.StatusUnauthorized)
		return
	}
	authSession, err := h.Auth.Session(request.Context(), cookie.Value)
	if err != nil {
		directFailureLog("session", user.ID)
		http.Error(writer, "authentication is required", http.StatusUnauthorized)
		return
	}
	hostID, selectionErr := selectHostID(authSession.SelectedHostID, request.URL.Query().Get("hostId"))
	if selectionErr != nil {
		directFailureLog("host-selection", hostID)
		http.Error(writer, "the selected host is required", http.StatusConflict)
		return
	}
	roots := h.rootsForHost(hostID)
	if len(roots) == 0 {
		directFailureLog("configuration", hostID)
		http.Error(writer, "direct file access is not configured", http.StatusConflict)
		return
	}
	actor := hosts.User{ID: user.ID, Role: user.Role}
	var sshConnection *remote.SSHConnection
	if h.HostConnections != nil {
		sshConnection, err = h.HostConnections.ConnectDirect(request.Context(), actor, hostID, h.HostKey)
	} else {
		connection, resolveErr := h.Direct.Resolve(request.Context(), actor, hostID)
		if resolveErr == nil {
			sshConnection, err = h.SSH.Connect(request.Context(), connection, h.HostKey)
		} else {
			err = resolveErr
		}
	}
	if err != nil {
		status := http.StatusBadGateway
		if errors.Is(err, remote.ErrUnauthorized) || errors.Is(err, hosts.ErrDenied) {
			status = http.StatusForbidden
		}
		directFailureLog("resolve", hostID)
		record(h.Audit, request.Context(), user, "file.direct.session.failure", hostID, "stage:resolve", "failed", "direct file session failed at host resolution")
		http.Error(writer, "direct file access is unavailable", status)
		return
	}
	defer sshConnection.Close()
	client, err := sshConnection.OpenSFTP()
	if err != nil {
		directFailureLog("sftp", hostID)
		record(h.Audit, request.Context(), user, "file.direct.session.failure", hostID, "stage:sftp", "failed", "direct file session failed at SFTP subsystem")
		http.Error(writer, "direct SFTP is unavailable", http.StatusBadGateway)
		return
	}
	defer client.Close()
	realRoots, err := resolveRoots(client, roots)
	if err != nil {
		directFailureLog("roots", hostID)
		record(h.Audit, request.Context(), user, "file.direct.session.failure", hostID, "stage:roots", "failed", "direct file session failed at configured roots")
		http.Error(writer, "direct file roots are unavailable", http.StatusConflict)
		return
	}

	upgrader := websocket.Upgrader{ReadBufferSize: 4096, WriteBufferSize: 4096, CheckOrigin: sameOrigin}
	ws, err := upgrader.Upgrade(writer, request, nil)
	if err != nil {
		return
	}
	defer ws.Close()
	state := &session{
		client: client,
		roots:  realRoots,
		hostID: hostID,
		canManage: func() bool {
			return hosts.RequireLevel(h.Levels, actor, hostID, hosts.LevelManage) == nil
		},
	}
	defer state.cleanup()
	sessionID := randomID()
	record(h.Audit, request.Context(), user, "file.direct.session.open", hostID, sessionID, "success", "direct SFTP session opened")
	defer record(h.Audit, request.Context(), user, "file.direct.session.close", hostID, sessionID, "success", "direct SFTP session closed")

	var writeMu sync.Mutex
	write := func(value any) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		_ = ws.SetWriteDeadline(time.Now().Add(15 * time.Second))
		return ws.WriteJSON(value)
	}
	if write(map[string]string{"type": "opened"}) != nil {
		return
	}
	ws.SetReadLimit(maxMessageBytes)
	_ = ws.SetReadDeadline(time.Now().Add(90 * time.Second))
	ws.SetPongHandler(func(string) error { return ws.SetReadDeadline(time.Now().Add(90 * time.Second)) })
	// Without server pings an idle session (e.g. a file open in the editor)
	// hit the read deadline after 90s and later operations failed with
	// "not connected". Browsers answer protocol pings automatically.
	stopHeartbeat := make(chan struct{})
	defer close(stopHeartbeat)
	go func() {
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-stopHeartbeat:
				return
			case <-ticker.C:
				writeMu.Lock()
				err := ws.WriteControl(websocket.PingMessage, nil, time.Now().Add(15*time.Second))
				writeMu.Unlock()
				if err != nil {
					return
				}
			}
		}
	}()
	for {
		kind, body, readErr := ws.ReadMessage()
		if readErr != nil || kind != websocket.TextMessage {
			return
		}
		_ = ws.SetReadDeadline(time.Now().Add(90 * time.Second))
		var message browserMessage
		if json.Unmarshal(body, &message) != nil {
			_ = write(map[string]string{"type": "error", "error": "file request is invalid"})
			continue
		}
		switch message.Type {
		case "ping":
			if write(map[string]string{"type": "pong"}) != nil {
				return
			}
		case "close":
			return
		case "file":
			action := directFileAction(message.Request.Action)
			if refused := fileaccess.CheckRead(func() bool {
				return hosts.RequireLevel(h.Levels, actor, hostID, hosts.LevelManage) == nil
			}, fileaccess.RequestPaths(message.Request.Path, message.Request.Target, message.Request.Paths)...); refused != nil {
				record(h.Audit, request.Context(), user, action, hostID, sessionID, "failed", "sensitive file refused")
				if write(map[string]string{"type": "error", "error": refused.Error()}) != nil {
					return
				}
				continue
			}
			if err := state.handle(message.Request, write); err != nil {
				record(h.Audit, request.Context(), user, action, hostID, sessionID, "failed", "direct file operation failed")
				if write(map[string]string{"type": "error", "error": clientMessage(err)}) != nil {
					return
				}
				continue
			}
			record(h.Audit, request.Context(), user, action, hostID, sessionID, "success", "direct file operation completed")
		default:
			_ = write(map[string]string{"type": "error", "error": "file message is unsupported"})
		}
	}
}

func (s *session) handle(request protocol.FileRequest, write func(any) error) error {
	if request.Action == "read" || request.Action == "write" || request.Action == "chmod" || request.Action == "rename" || request.Action == "move" || strings.HasPrefix(request.Action, "upload.") {
		mu := directEditLock(s.hostID, request.Path)
		mu.Lock()
		defer mu.Unlock()
	}
	switch request.Action {
	case "capabilities":
		return write(map[string]any{"type": "data", "payload": map[string]any{"revision": true, "chmod": true, "writeConcurrency": "panel-process", "externalWriterCAS": false, "noReplaceMove": s.supportsNoReplaceMove(), "directoryMove": false, "archive": true, "deleteTree": true, "dirSize": true}})
	case "chmod":
		mode, err := fileaccess.PermissionMode(request.Mode)
		if err != nil {
			return err
		}
		value, err := s.resolve(request.Path, false)
		if err != nil {
			return err
		}
		existing, err := s.client.Lstat(value)
		if err != nil {
			return err
		}
		if s.isRoot(value) || existing.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky|os.ModeSymlink) != 0 {
			return errPathDenied
		}
		if err = s.client.Chmod(value, os.FileMode(mode)); err != nil {
			return err
		}
		info, err := s.client.Stat(value)
		if err != nil {
			return err
		}
		if info.Mode().Perm() != os.FileMode(mode) {
			return errors.New("permission verification failed")
		}
		return write(map[string]any{"type": "data", "payload": map[string]any{"success": true, "mode": fileaccess.PermissionMetadata(info.Mode())}})
	case "drives":
		return write(map[string]any{"type": "data", "payload": append([]string(nil), s.roots...)})
	case "stat":
		value, err := s.resolve(request.Path, false)
		if err != nil {
			return err
		}
		info, err := s.client.Stat(value)
		if err != nil {
			return err
		}
		return write(map[string]any{"type": "data", "payload": entry(value, info)})
	case "dirsize":
		value, err := s.resolve(request.Path, false)
		if err != nil {
			return err
		}
		if fileaccess.VirtualTree(value) {
			return write(map[string]any{"type": "data", "payload": map[string]any{"success": true, "size": 0, "files": 0, "partial": false, "virtual": true}})
		}
		counter := fileaccess.NewDirSizeCounter(time.Now())
		for walker := s.client.Walk(value); walker.Step(); {
			if walker.Stat() != nil && walker.Stat().IsDir() && fileaccess.VirtualTree(walker.Path()) {
				walker.SkipDir()
				continue
			}
			if !counter.Add(walker.Stat(), walker.Err(), time.Now()) {
				break
			}
		}
		size := counter.Result()
		return write(map[string]any{"type": "data", "payload": map[string]any{"success": true, "size": size.Size, "files": size.Files, "partial": size.Partial}})
	case "list":
		value, err := s.resolve(request.Path, false)
		if err != nil {
			return err
		}
		items, err := s.client.ReadDir(value)
		if err != nil {
			return err
		}
		entries := make([]protocol.FileEntry, 0, len(items))
		for _, item := range items {
			entries = append(entries, entry(path.Join(value, item.Name()), item))
		}
		return write(map[string]any{"type": "data", "payload": entries})
	case "search":
		value, err := s.resolve(request.Path, false)
		if err != nil {
			return err
		}
		query := strings.TrimSpace(request.Target)
		if query == "" || len(query) > 128 {
			return errors.New("search query is invalid")
		}
		// Recursive like the Agent's search, bounded in matches and in the
		// entries visited so a huge tree cannot hold the session.
		needle := strings.ToLower(query)
		entries := make([]protocol.FileEntry, 0, 32)
		walker := s.client.Walk(value)
		for visited := 0; walker.Step() && len(entries) < 200 && visited < 20000; visited++ {
			if walker.Err() != nil {
				if walker.Stat() != nil && walker.Stat().IsDir() {
					walker.SkipDir()
				}
				continue
			}
			info := walker.Stat()
			if walker.Path() == value || info == nil {
				continue
			}
			if strings.Contains(strings.ToLower(info.Name()), needle) {
				entries = append(entries, entry(walker.Path(), info))
			}
		}
		return write(map[string]any{"type": "data", "payload": entries})
	case "read":
		value, err := s.resolve(request.Path, false)
		if err != nil {
			return err
		}
		if request.Length <= 0 || request.Length > 256<<10 {
			request.Length = 256 << 10
		}
		file, err := s.client.Open(value)
		if err != nil {
			return err
		}
		defer file.Close()
		if request.Offset > 0 {
			if _, err = file.Seek(request.Offset, io.SeekStart); err != nil {
				return err
			}
		}
		data := make([]byte, request.Length)
		count, readErr := file.Read(data)
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			return readErr
		}
		payload := map[string]any{"content": string(data[:count]), "offset": request.Offset, "length": count, "eof": count < int(request.Length), "revision": fileaccess.Revision(data[:count]), "concurrency": "panel-process", "externalWriterCAS": false}
		// Text in another encoding (GBK, Big5...) loses its bytes as a string;
		// the raw bytes let the editor detect and show it.
		if !utf8.Valid(data[:count]) {
			payload["raw"] = data[:count]
		}
		return write(map[string]any{"type": "data", "payload": payload})
	case "write":
		value, err := s.resolve(request.Path, true)
		if err != nil {
			return err
		}
		var data []byte
		if len(request.Data) == 0 || json.Unmarshal(request.Data, &data) != nil || len(data) > 256<<10 {
			return errors.New("file content is invalid")
		}
		if request.ExpectedRevision != "" {
			previous, err := s.client.Open(value)
			if err != nil {
				return fileaccess.ErrConflict
			}
			content, readErr := io.ReadAll(io.LimitReader(previous, (256<<10)+1))
			_ = previous.Close()
			if readErr != nil || len(content) > 256<<10 || fileaccess.Revision(content) != request.ExpectedRevision {
				return fileaccess.ErrConflict
			}
		}
		destination := value
		flags := os.O_WRONLY | os.O_CREATE | os.O_EXCL
		var originalMode os.FileMode
		if request.ExpectedRevision != "" {
			if _, supported := s.client.HasExtension("posix-rename@openssh.com"); !supported {
				return errors.New("atomic text replacement is unsupported by this SFTP server")
			}
			info, err := s.client.Stat(value)
			if err != nil {
				return err
			}
			if info.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 {
				return errors.New("special permission bits cannot be preserved by text editing")
			}
			originalMode = info.Mode().Perm()
			destination = path.Join(path.Dir(value), ".panel-edit-"+randomID())
		}
		file, err := s.client.OpenFile(destination, flags)
		if err != nil {
			return err
		}
		if destination != value {
			defer s.client.Remove(destination)
		}
		_, writeErr := file.Write(data)
		closeErr := file.Close()
		if writeErr != nil {
			return writeErr
		}
		if closeErr != nil {
			return closeErr
		}
		if destination != value {
			original, err := s.client.Stat(value)
			if err != nil {
				return err
			}
			owner, ok := original.Sys().(*sftp.FileStat)
			if !ok {
				return errors.New("file ownership is unavailable")
			}
			staged, err := s.client.Stat(destination)
			if err != nil {
				return err
			}
			stagedOwner, ok := staged.Sys().(*sftp.FileStat)
			if !ok {
				return errors.New("file ownership is unavailable")
			}
			if stagedOwner.UID != owner.UID || stagedOwner.GID != owner.GID {
				if err = s.client.Chown(destination, int(owner.UID), int(owner.GID)); err != nil {
					return err
				}
			}
			if err = s.client.Chmod(destination, originalMode); err != nil {
				return err
			}
			if err = s.client.PosixRename(destination, value); err != nil {
				return err
			}
		}
		return write(map[string]any{"type": "data", "payload": map[string]any{"success": true, "size": len(data)}})
	case "mkdir":
		value, err := s.resolve(request.Path, true)
		if err != nil {
			return err
		}
		if err := s.client.Mkdir(value); err != nil {
			return err
		}
		return write(map[string]any{"type": "data", "payload": map[string]any{"success": true, "path": value}})
	case "copy":
		from, err := s.resolve(request.Path, false)
		if err != nil || s.isRoot(from) || fileaccess.Protected(from) {
			return errPathDenied
		}
		to, err := s.resolve(request.Target, true)
		if err != nil {
			return err
		}
		if _, err := s.client.Lstat(to); err == nil {
			return errors.New("target already exists")
		}
		info, err := s.client.Stat(from)
		if err != nil || !info.Mode().IsRegular() || info.Size() > 256<<20 {
			return errors.New("file copy is invalid")
		}
		source, err := s.client.Open(from)
		if err != nil {
			return err
		}
		destination, err := s.client.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
		if err != nil {
			_ = source.Close()
			return err
		}
		_, copyErr := io.Copy(destination, source)
		closeErr := destination.Close()
		_ = source.Close()
		if copyErr != nil {
			_ = s.client.Remove(to)
			return copyErr
		}
		if closeErr != nil {
			_ = s.client.Remove(to)
			return closeErr
		}
		return write(map[string]any{"type": "data", "payload": map[string]any{"success": true, "path": to, "size": info.Size()}})
	case "archive.create":
		if len(request.Paths) == 0 || len(request.Paths) > 1000 {
			return fileaccess.ErrArchiveSources
		}
		sources := make([]string, 0, len(request.Paths))
		for _, candidate := range request.Paths {
			source, err := s.resolve(candidate, false)
			if err != nil || s.isRoot(source) {
				return errPathDenied
			}
			sources = append(sources, source)
		}
		target, err := s.resolve(request.Target, true)
		if err != nil {
			return err
		}
		summary, err := fileaccess.CreateArchive(sftpArchiveFS{s.client}, sources, target)
		if err != nil {
			return err
		}
		return write(map[string]any{"type": "data", "payload": map[string]any{"success": true, "path": target, "files": summary.Files, "dirs": summary.Dirs, "bytes": summary.Bytes, "skipped": summary.Skipped}})
	case "archive.extract":
		source, err := s.resolve(request.Path, false)
		if err != nil {
			return err
		}
		target, err := s.resolve(request.Target, true)
		if err != nil {
			return err
		}
		summary, err := fileaccess.ExtractArchive(sftpArchiveFS{s.client}, source, target)
		if err != nil {
			return err
		}
		return write(map[string]any{"type": "data", "payload": map[string]any{"success": true, "path": target, "files": summary.Files, "dirs": summary.Dirs, "bytes": summary.Bytes, "skipped": summary.Skipped}})
	case "delete_tree":
		value, err := s.resolve(request.Path, false)
		if err != nil || s.isRoot(value) || fileaccess.Protected(value) {
			return errPathDenied
		}
		if _, err := s.client.Lstat(value); err != nil {
			return err
		}
		if err := removeTree(s.client, value); err != nil {
			return err
		}
		return write(map[string]any{"type": "data", "payload": map[string]bool{"success": true}})
	case "delete", "rmdir":
		value, err := s.resolve(request.Path, false)
		if err != nil || s.isRoot(value) || fileaccess.Protected(value) {
			return errPathDenied
		}
		info, err := s.client.Lstat(value)
		if err != nil {
			return err
		}
		if info.IsDir() {
			err = s.client.RemoveDirectory(value)
		} else {
			err = s.client.Remove(value)
		}
		if err != nil {
			return err
		}
		return write(map[string]any{"type": "data", "payload": map[string]bool{"success": true}})
	case "rename", "move":
		from, err := s.resolve(request.Path, false)
		if err != nil || s.isRoot(from) || fileaccess.Protected(from) {
			return errPathDenied
		}
		to, err := s.resolve(request.Target, true)
		if err != nil {
			return err
		}
		if _, err := s.client.Lstat(to); err == nil {
			return errors.New("target already exists")
		}
		info, err := s.client.Lstat(from)
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return errors.New("atomic no-replace move supports regular files only on this SFTP connection")
		}
		if _, supported := s.client.HasExtension("hardlink@openssh.com"); !supported {
			return errors.New("atomic no-replace move is unsupported by this SFTP server")
		}
		// Link creates the target exclusively at the remote filesystem, not
		// by checking existence and then performing an overwriting rename.
		if err = s.client.Link(from, to); err != nil {
			return err
		}
		if err = s.client.Remove(from); err != nil {
			return errors.New("move incomplete; source and target both retained; inspect before retry")
		}
		return write(map[string]any{"type": "data", "payload": map[string]string{"path": to}})
	case "upload.begin":
		return s.beginUpload(request, write)
	case "upload.chunk":
		return s.writeUpload(request, write)
	case "upload.finalize":
		return s.finalizeUpload(request, write)
	case "download":
		return s.download(request, write)
	default:
		return errFileAction
	}
}

func (s *session) beginUpload(request protocol.FileRequest, write func(any) error) error {
	if request.Size < 0 || request.Size > maxTransferBytes || request.Offset != 0 || s.upload != nil {
		if request.Size > maxTransferBytes {
			return errUploadTooLarge
		}
		return errors.New("upload parameters are invalid")
	}
	final, err := s.resolve(request.Path, true)
	if err != nil {
		return err
	}
	if _, err := s.client.Lstat(final); err == nil {
		return errors.New("target already exists")
	}
	temporary, err := s.resolve(path.Join(path.Dir(final), "."+path.Base(final)+".v4-upload-"+randomID()), true)
	if err != nil {
		return err
	}
	file, err := s.client.OpenFile(temporary, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
	if err != nil {
		return err
	}
	s.upload = &upload{final: final, temporary: temporary, file: file, hash: sha256.New(), size: request.Size}
	return write(map[string]any{"type": "data", "payload": map[string]any{"success": true, "action": "upload.begin", "path": final, "size": request.Size, "offset": 0}})
}

func (s *session) writeUpload(request protocol.FileRequest, write func(any) error) error {
	upload := s.upload
	if upload == nil || request.Offset != upload.written || request.Sequence != upload.nextSequence {
		return errors.New("upload sequence is invalid")
	}
	var data []byte
	if len(request.Data) == 0 || json.Unmarshal(request.Data, &data) != nil || len(data) > maxChunkBytes {
		return errors.New("upload chunk is invalid")
	}
	next := upload.written + int64(len(data))
	if next < upload.written || next > maxTransferBytes {
		_ = upload.file.Close()
		_ = s.client.Remove(upload.temporary)
		s.upload = nil
		return errUploadTooLarge
	}
	if upload.size > 0 && next > upload.size {
		return errors.New("upload size is invalid")
	}
	if _, err := upload.file.Write(data); err != nil {
		return err
	}
	_, _ = upload.hash.Write(data)
	upload.written += int64(len(data))
	upload.nextSequence++
	return write(map[string]any{"type": "data", "payload": map[string]any{"success": true, "action": "upload.chunk", "sequence": request.Sequence, "offset": request.Offset, "size": len(data)}})
}

func (s *session) finalizeUpload(request protocol.FileRequest, write func(any) error) error {
	upload := s.upload
	s.upload = nil
	if upload == nil {
		return errors.New("upload session is unavailable")
	}
	if err := upload.file.Close(); err != nil {
		_ = s.client.Remove(upload.temporary)
		return err
	}
	checksum := hex.EncodeToString(upload.hash.Sum(nil))
	if upload.written > maxTransferBytes {
		_ = s.client.Remove(upload.temporary)
		return errUploadTooLarge
	}
	if (upload.size > 0 && upload.written != upload.size) || (request.Checksum != "" && !strings.EqualFold(strings.TrimSpace(request.Checksum), checksum)) {
		_ = s.client.Remove(upload.temporary)
		return errors.New("upload checksum or size is invalid")
	}
	if _, err := s.client.Lstat(upload.final); err == nil {
		_ = s.client.Remove(upload.temporary)
		return errors.New("target already exists")
	}
	if !s.supportsNoReplaceMove() {
		_ = s.client.Remove(upload.temporary)
		return errors.New("server cannot publish uploads without replacing an existing target")
	}
	if err := s.client.Link(upload.temporary, upload.final); err != nil {
		_ = s.client.Remove(upload.temporary)
		return err
	}
	if err := s.client.Remove(upload.temporary); err != nil {
		return errors.New("upload published but temporary file cleanup failed")
	}
	info, err := s.client.Stat(upload.final)
	if err != nil {
		return err
	}
	verified, err := s.client.Open(upload.final)
	if err != nil {
		return err
	}
	digest := sha256.New()
	readBytes, readErr := io.CopyBuffer(digest, verified, make([]byte, 64<<10))
	closeErr := verified.Close()
	if readErr != nil || closeErr != nil || info.Size() != upload.written || readBytes != upload.written || hex.EncodeToString(digest.Sum(nil)) != checksum {
		return errors.New("published upload failed readback verification; inspect target before retrying")
	}
	return write(map[string]any{"type": "data", "payload": map[string]any{"success": true, "action": "upload.finalize", "path": upload.final, "size": info.Size(), "checksum": checksum}})
}

func (s *session) download(request protocol.FileRequest, write func(any) error) error {
	if request.Offset < 0 {
		return errors.New("download offset is invalid")
	}
	value, err := s.resolve(request.Path, false)
	if err != nil {
		return err
	}
	file, err := s.client.Open(value)
	if err != nil {
		return err
	}
	defer file.Close()
	info, err := s.client.Stat(value)
	if err != nil {
		return err
	}
	if request.Offset > info.Size() {
		return errors.New("download offset is invalid")
	}
	if request.Length > maxTransferBytes || request.Length <= 0 && info.Size()-request.Offset > maxTransferBytes {
		return errDownloadTooLarge
	}
	if _, err := file.Seek(request.Offset, io.SeekStart); err != nil {
		return err
	}
	length := request.Length
	if length <= 0 || length > maxChunkBytes {
		length = maxChunkBytes
	}
	remaining := info.Size() - request.Offset

	buffer := make([]byte, length)
	offset, sequence := request.Offset, request.Sequence
	for {
		if remaining <= 0 {
			return write(map[string]any{"type": "data", "payload": map[string]any{"action": "download.finalize", "sequence": sequence}})
		}
		if int64(len(buffer)) > remaining {
			buffer = buffer[:int(remaining)]
		}
		count, readErr := file.Read(buffer)
		if count > 0 {
			encoded, err := json.Marshal(buffer[:count])
			if err != nil {
				return err
			}
			payload := protocol.FileRequest{Action: "download.chunk", Offset: offset, Sequence: sequence, Data: encoded}
			if err := write(map[string]any{"type": "data", "payload": payload}); err != nil {
				return err
			}
			offset += int64(count)
			sequence++
			remaining -= int64(count)
		}
		if errors.Is(readErr, io.EOF) {
			return write(map[string]any{"type": "data", "payload": map[string]any{"action": "download.finalize", "sequence": sequence}})
		}
		if readErr != nil {
			return readErr
		}
	}
}

func (s *session) resolve(raw string, allowMissing bool) (string, error) {
	if raw == "" || strings.ContainsRune(raw, 0) {
		return "", errPathDenied
	}
	cleaned := path.Clean(raw)
	for _, root := range s.roots {
		candidate := cleaned
		if !remoteAbsolute(candidate) {
			candidate = path.Join(root, candidate)
		}
		if !within(root, candidate) {
			continue
		}
		resolved, err := resolvePath(s.client, candidate, allowMissing)
		if err != nil || !within(root, resolved) {
			continue
		}
		if refused := fileaccess.CheckRead(s.canManage, resolved); refused != nil {
			return "", refused
		}
		return resolved, nil
	}
	return "", errPathDenied
}

func resolvePath(client *sftp.Client, candidate string, allowMissing bool) (string, error) {
	if real, err := client.RealPath(candidate); err == nil {
		return path.Clean(real), nil
	}
	if !allowMissing {
		return "", errPathDenied
	}
	missing := []string{}
	probe := candidate
	for range 128 {
		real, err := client.RealPath(probe)
		if err == nil {
			for index := len(missing) - 1; index >= 0; index-- {
				real = path.Join(real, missing[index])
			}
			return path.Clean(real), nil
		}
		parent := path.Dir(probe)
		if parent == probe {
			break
		}
		missing = append(missing, path.Base(probe))
		probe = parent
	}
	return "", errPathDenied
}

func resolveRoots(client *sftp.Client, values []string) ([]string, error) {
	roots := make([]string, 0, len(values))
	for _, value := range values {
		real, err := client.RealPath(value)
		if err != nil {
			return nil, err
		}
		info, err := client.Stat(real)
		if err != nil || !info.IsDir() {
			return nil, errors.New("configured root is unavailable")
		}
		roots = append(roots, path.Clean(real))
	}
	return roots, nil
}

func normalizedRoots(values []string) []string {
	roots := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if remoteAbsolute(value) {
			roots = append(roots, path.Clean(value))
		}
	}
	return roots
}

// selectHostID prefers the explicit V8 WebSocket host query after the HTTP
// gateway has authorized it. The browser keeps host context in its V8 store,
// while the persisted session may legitimately lag after a restart. When both
// values are present they must agree; Direct.Resolve performs the final host
// authorization before any SSH material is resolved.
func selectHostID(sessionHostID, requestedHostID string) (string, error) {
	sessionHostID = strings.TrimSpace(sessionHostID)
	requestedHostID = strings.TrimSpace(requestedHostID)
	if requestedHostID != "" {
		if sessionHostID != "" && sessionHostID != requestedHostID {
			return "", errors.New("host selection mismatch")
		}
		return requestedHostID, nil
	}
	if sessionHostID == "" {
		return "", errors.New("host selection is missing")
	}
	return sessionHostID, nil
}

func (s *session) isRoot(value string) bool {
	for _, root := range s.roots {
		if value == root {
			return true
		}
	}
	return false
}

func within(root, candidate string) bool {
	root, candidate = path.Clean(root), path.Clean(candidate)
	if root == "/" {
		return remoteAbsolute(candidate)
	}
	return candidate == root || strings.HasPrefix(candidate, root+"/")
}

func remoteAbsolute(value string) bool {
	if path.IsAbs(value) {
		return true
	}
	return len(value) >= 3 && ((value[0] >= 'a' && value[0] <= 'z') || (value[0] >= 'A' && value[0] <= 'Z')) && value[1] == ':' && value[2] == '/'
}

func (s *session) cleanup() {
	if s.upload == nil {
		return
	}
	_ = s.upload.file.Close()
	_ = s.client.Remove(s.upload.temporary)
	s.upload = nil
}

func entry(fullPath string, info os.FileInfo) protocol.FileEntry {
	return protocol.FileEntry{Name: path.Base(fullPath), Path: fullPath, Directory: info.IsDir(), Size: info.Size(), ModifiedAt: info.ModTime().UTC().Format(time.RFC3339Nano), Mode: fileaccess.PermissionMetadata(info.Mode())}
}

func directFileAction(value string) string {
	if value == "" {
		return "file.direct.operation"
	}
	return "file.direct." + value
}

func clientMessage(err error) string {
	switch {
	case errors.Is(err, fileaccess.ErrConflict):
		return fileaccess.ErrConflict.Error()
	case errors.Is(err, errPathDenied):
		return "file path is denied"
	case errors.Is(err, errFileAction):
		return "file operation is unsupported"
	case errors.Is(err, errUploadTooLarge):
		return "upload exceeds maximum size"
	case errors.Is(err, errDownloadTooLarge):
		return "download exceeds maximum size"
	default:
		return "direct file operation failed"
	}
}

// directFailureStage turns transport errors into a safe, low-cardinality
// diagnostic label. The label is written to audit metadata instead of the
// remote error text, which may contain host names or command details.
func directFailureStage(err error, fallback string) string {
	switch {
	case errors.Is(err, remote.ErrSSHHostKey):
		return "host-key"
	case errors.Is(err, remote.ErrSSHAuth):
		return "authentication"
	case errors.Is(err, remote.ErrTimeout):
		return "timeout"
	case errors.Is(err, remote.ErrSSHConnect):
		return "ssh"
	default:
		return fallback
	}
}

func directFailureLog(stage, hostID string) {
	// Keep diagnostics deliberately low-cardinality and free of remote error
	// text, credentials, paths, or other request data.
	log.Printf("directfile session failure stage=%s host=%s", stage, hostID)
}

func record(recorder audit.Recorder, ctx context.Context, user auth.User, action, hostID, target, outcome, message string) {
	audit.RecordBestEffort(ctx, recorder, audit.Event{UserID: user.ID, Username: user.Username, Role: user.Role, Action: action, HostID: hostID, Target: target, Outcome: outcome, Message: message})
}

func randomID() string {
	value := make([]byte, 12)
	if _, err := rand.Read(value); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return base64.RawURLEncoding.EncodeToString(value)
}

func sameOrigin(request *http.Request) bool {
	origin := request.Header.Get("Origin")
	if origin == "" {
		return true
	}
	value, err := http.NewRequest(http.MethodGet, origin, nil)
	return err == nil && value.URL.Host == request.Host
}

func (s *session) supportsNoReplaceMove() bool {
	_, supported := s.client.HasExtension("hardlink@openssh.com")
	return supported
}
