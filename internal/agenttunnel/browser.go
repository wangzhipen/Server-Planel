package agenttunnel

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent"
	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/agentsession"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/fileaccess"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/remote"
	"github.com/gorilla/websocket"
)

const browserSessionCookie = "panel_v4_session"

// BrowserHandler bridges an authenticated browser to a single purpose-bound
// Agent channel. TCP and HTTP targets are checked by the server policy before
// an Agent can open the local connection.
type BrowserHandler struct {
	Auth            *auth.Service
	Sessions        *agentsession.Manager
	Tunnel          *Manager
	HostConnections interface {
		OpenAgent(context.Context, hosts.User, string, agentsession.Purpose, ...func(*agentsession.Session)) (agentsession.Session, *Channel, error)
		CloseAgent(string)
	}
	Agents interface {
		ByHost(context.Context, string) (agent.Record, error)
	}
	Desktop interface {
		Get(string, string) (remote.Session, error)
		Close(string)
	}
	// Levels answers host permission levels; file requests naming a
	// sensitive path need manage (fileaccess.Sensitive). Without it only
	// administrators may name one.
	Levels       hosts.LevelChecker
	TargetPolicy remote.TargetPolicy
	Audit        audit.Recorder
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

func browserSessionAuditAction(purpose agentsession.Purpose) string {
	switch purpose {
	case agentsession.Shell:
		return "terminal.agent.shell.session"
	case agentsession.PowerShell:
		return "terminal.agent.powershell.session"
	case agentsession.File:
		return "file.agent.session"
	case agentsession.Transfer:
		return "transfer.agent.session"
	case agentsession.Operations:
		return "host.operations.agent.session"
	case agentsession.Software:
		return "software.agent.session"
	case agentsession.RDP, agentsession.VNC:
		return "remote_desktop.session"
	case agentsession.TCP:
		return "network.tunnel.session"
	default:
		return ""
	}
}

type pendingFileAudit struct {
	action           string
	target           string
	record           bool
	awaitDownloadEnd bool
}

const maxPendingFileAudits = 64

// browserPingInterval keeps idle browser sockets (and proxies in front of
// the panel) from timing out; it is a var so tests can shorten it.
var browserPingInterval = 25 * time.Second

type fileAuditQueue struct {
	mu      sync.Mutex
	pending []pendingFileAudit
}

func (q *fileAuditQueue) Enqueue(value pendingFileAudit) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.pending) >= maxPendingFileAudits {
		return false
	}
	q.pending = append(q.pending, value)
	return true
}

func (q *fileAuditQueue) Receive(frame protocol.TunnelFrame) (pendingFileAudit, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.pending) == 0 {
		return pendingFileAudit{}, false
	}
	pending := q.pending[0]
	if pending.awaitDownloadEnd && frame.Type != "error" && !downloadFinalized(frame) {
		return pendingFileAudit{}, false
	}
	q.pending = q.pending[1:]
	return pending, true
}

func downloadFinalized(frame protocol.TunnelFrame) bool {
	var result struct {
		Action string `json:"action"`
	}
	return frame.Type == "data" && json.Unmarshal(frame.Payload, &result) == nil && (result.Action == "download.finalize" || result.Action == "download.segment")
}

func browserFileAudit(purpose agentsession.Purpose, payload json.RawMessage) pendingFileAudit {
	var request protocol.FileRequest
	if json.Unmarshal(payload, &request) != nil {
		return pendingFileAudit{action: "file.agent.operation", record: true}
	}
	prefix := "file.agent."
	if purpose == agentsession.Transfer {
		prefix = "transfer.agent."
	}
	switch request.Action {
	case "capabilities", "chmod", "drives", "stat", "dirsize", "list", "search", "read", "write", "mkdir", "copy", "rename", "move", "delete", "delete_tree", "archive.create", "archive.extract", "upload.begin", "upload.finalize", "upload.cancel", "download", "clipboard.read", "clipboard.write":
		return pendingFileAudit{action: prefix + request.Action, target: fileAuditTarget(request), record: true, awaitDownloadEnd: request.Action == "download"}
	case "upload.chunk":
		return pendingFileAudit{}
	default:
		return pendingFileAudit{action: prefix + "operation", record: true}
	}
}

// fileAuditTarget names what an operation changed or took off the host.
// Browsing stays nameless: the session is enough, and folders are not a record.
func fileAuditTarget(request protocol.FileRequest) string {
	switch request.Action {
	case "capabilities", "drives", "stat", "dirsize", "list", "search":
		return ""
	}
	name := request.Path
	if name == "" && len(request.Paths) > 0 {
		name = request.Paths[0]
		if len(request.Paths) > 1 {
			name = fmt.Sprintf("%s (+%d)", name, len(request.Paths)-1)
		}
	}
	if request.Target != "" {
		if name == "" {
			return request.Target
		}
		return name + " -> " + request.Target
	}
	return name
}

// agentFileReason is the Agent's own error for a failed file operation.
func agentFileReason(frame protocol.TunnelFrame) string {
	var result struct {
		Error   string `json:"error"`
		Message string `json:"message"`
	}
	if json.Unmarshal(frame.Payload, &result) == nil {
		return audit.Reason(firstNonEmpty(result.Error, result.Message), 200)
	}
	return audit.Reason(string(frame.Payload), 200)
}

func agentFileOutcome(frame protocol.TunnelFrame) string {
	if frame.Type == "error" {
		return "failed"
	}
	var result struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(frame.Payload, &result) == nil && result.Error != "" {
		return "failed"
	}
	return "success"
}

func (h *BrowserHandler) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet || h == nil || h.Auth == nil || h.Sessions == nil || h.Tunnel == nil {
		writer.WriteHeader(http.StatusNotFound)
		return
	}
	cookie, err := request.Cookie(browserSessionCookie)
	if err != nil {
		http.Error(writer, "authentication is required", http.StatusUnauthorized)
		return
	}
	user, err := h.Auth.CurrentUser(request.Context(), cookie.Value)
	if err != nil {
		http.Error(writer, "authentication is required", http.StatusUnauthorized)
		return
	}
	hostID := request.URL.Query().Get("hostId")
	purpose := agentsession.Purpose(request.URL.Query().Get("purpose"))
	if purpose == agentsession.Software {
		http.Error(writer, "software sessions are service-owned", http.StatusBadRequest)
		return
	}
	if purpose == agentsession.TCP {
		policy := h.TargetPolicy
		if policy.Resolver == nil && len(policy.AllowedCIDRs) == 0 && len(policy.BlockedCIDRs) == 0 && len(policy.AllowedPorts) == 0 && len(policy.BlockedPorts) == 0 {
			policy = remote.DefaultTargetPolicy()
		}
		if _, targetErr := policy.ValidateTarget(request.Context(), request.URL.Query().Get("target")); targetErr != nil {
			http.Error(writer, "tcp target rejected", http.StatusForbidden)
			return
		}
	}
	if purpose == agentsession.HTTP {
		policy := h.TargetPolicy
		if policy.Resolver == nil && len(policy.AllowedCIDRs) == 0 && len(policy.BlockedCIDRs) == 0 && len(policy.AllowedPorts) == 0 && len(policy.BlockedPorts) == 0 {
			policy = remote.DefaultTargetPolicy()
		}
		if _, targetErr := policy.ValidateTarget(request.Context(), request.URL.Query().Get("target")); targetErr != nil {
			http.Error(writer, "http target rejected", http.StatusForbidden)
			return
		}
	}
	// The target must be on the session before the Agent "open" frame is
	// sent: the Agent resolves the TCP/HTTP target or desktop endpoint from
	// that frame and falls back to its defaults when it is missing.
	target, targetScheme, targetMode := "", "", ""
	if purpose == agentsession.TCP || purpose == agentsession.HTTP {
		target = request.URL.Query().Get("target")
		targetScheme = request.URL.Query().Get("scheme")
	}
	if purpose == agentsession.RDP || purpose == agentsession.VNC {
		if h.Sessions != nil {
			if authErr := h.Sessions.Authorize(hosts.User{ID: user.ID, Role: user.Role}, hostID, purpose); authErr != nil {
				http.Error(writer, browserError(authErr), browserStatus(authErr))
				return
			}
		}
		if h.Desktop == nil {
			http.Error(writer, "desktop session unavailable", http.StatusServiceUnavailable)
			return
		}
		desktopID := request.URL.Query().Get("desktopSessionId")
		desktop, desktopErr := h.Desktop.Get(user.ID, desktopID)
		if desktopErr != nil || desktop.HostID != hostID || desktop.Protocol != remote.DesktopProtocol(purpose) {
			http.Error(writer, "desktop session rejected", http.StatusForbidden)
			return
		}
		// The browser only presents the opaque session id. The server resolves
		// the loopback target from the capability snapshot and carries it over
		// the authenticated Agent tunnel.
		target = desktop.Target
		targetMode = string(desktop.TargetSpec.Mode)
		defer h.Desktop.Close(desktopID)
		if h.Agents == nil {
			http.Error(writer, "desktop capability unavailable", http.StatusServiceUnavailable)
			return
		}
		record, readErr := h.Agents.ByHost(request.Context(), hostID)
		lanTarget := desktop.TargetSpec.Mode == remote.TargetLAN
		if readErr != nil || record.Status != "online" || (!lanTarget && !desktopPurposeAvailable(record.Identity.RemoteDesktop, purpose)) {
			http.Error(writer, "desktop protocol unavailable", http.StatusConflict)
			return
		}
	}
	withTarget := func(session *agentsession.Session) {
		session.Target, session.TargetScheme, session.TargetMode = target, targetScheme, targetMode
	}
	var session agentsession.Session
	var channel *Channel
	if h.HostConnections != nil {
		session, channel, err = h.HostConnections.OpenAgent(request.Context(), hosts.User{ID: user.ID, Role: user.Role}, hostID, purpose, withTarget)
	} else {
		session, err = h.Sessions.Open(request.Context(), hosts.User{ID: user.ID, Role: user.Role}, hostID, purpose)
		withTarget(&session)
	}
	if err != nil {
		http.Error(writer, browserError(err), browserStatus(err))
		return
	}
	if h.HostConnections != nil {
		defer h.HostConnections.CloseAgent(session.ID)
	} else {
		defer h.Sessions.Close(session.ID)
	}
	if h.HostConnections == nil {
		channel, err = h.Tunnel.OpenContext(request.Context(), session)
	}
	if err != nil {
		http.Error(writer, "agent tunnel is unavailable", http.StatusServiceUnavailable)
		return
	}
	if h.HostConnections == nil {
		defer h.Tunnel.Close(session.ID)
	}
	upgrader := websocket.Upgrader{ReadBufferSize: 64 << 10, WriteBufferSize: 64 << 10, CheckOrigin: browserOrigin}
	ws, err := upgrader.Upgrade(writer, request, nil)
	if err != nil {
		return
	}
	defer ws.Close()
	sessionAction := browserSessionAuditAction(session.Purpose)
	if sessionAction != "" {
		audit.RecordBestEffort(request.Context(), h.Audit, audit.Event{UserID: user.ID, Username: user.Username, Role: user.Role, Action: sessionAction + ".open", HostID: hostID, Target: session.ID, Outcome: "success", Message: "agent session opened"})
		defer func() {
			closeCtx, cancel := context.WithTimeout(context.WithoutCancel(request.Context()), 5*time.Second)
			defer cancel()
			audit.RecordBestEffort(closeCtx, h.Audit, audit.Event{UserID: user.ID, Username: user.Username, Role: user.Role, Action: sessionAction + ".close", HostID: hostID, Target: session.ID, Outcome: "success", Message: "agent session closed"})
		}()
	}
	// A bounded 256 KiB text write is Base64-encoded inside JSON. Keep
	// terminal/control sessions at 64 KiB, but allow the existing file
	// payload vocabulary to fit without truncating or closing the socket.
	limit := int64(64 * 1024)
	if session.Purpose == agentsession.File || session.Purpose == agentsession.Transfer {
		// Upload chunks of a current Agent are up to 512 KiB (base64 in JSON).
		limit = 768 * 1024
	} else if session.Purpose == agentsession.RDP || session.Purpose == agentsession.VNC {
		// Allow large clipboard pastes and dense desktop input bursts without closing the socket.
		limit = 1 << 20
	}
	ws.SetReadLimit(limit)
	_ = ws.SetReadDeadline(time.Now().Add(90 * time.Second))
	fileAudits := &fileAuditQueue{}
	var writeMu sync.Mutex
	write := func(value any) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		_ = ws.SetWriteDeadline(time.Now().Add(15 * time.Second))
		return ws.WriteJSON(value)
	}
	done := make(chan struct{})
	defer close(done)
	// An idle terminal sends nothing, so the read deadline above used to
	// close it after 90s ("connection lost, reconnecting"). Ping the browser
	// and let its automatic pong keep the socket open.
	ws.SetPongHandler(func(string) error { return ws.SetReadDeadline(time.Now().Add(90 * time.Second)) })
	go func() {
		ticker := time.NewTicker(browserPingInterval)
		defer ticker.Stop()
		for {
			select {
			case <-done:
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
	var desktopActivated sync.Once
	go func() {
		// When the Agent side ends (its provider exited, the session closed
		// or the channel failed) the browser must learn it: otherwise noVNC
		// or a terminal keeps showing a live session that no longer exists
		// and never reconnects. Closing the socket also ends the read loop.
		defer func() {
			writeMu.Lock()
			_ = ws.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, "agent session ended"), time.Now().Add(2*time.Second))
			writeMu.Unlock()
			_ = ws.Close()
		}()
		if session.Purpose == agentsession.Shell || session.Purpose == agentsession.PowerShell {
			relayTerminal(request.Context(), channel.Receive, write)
			return
		}
		for {
			frame, readErr := channel.Receive(request.Context())
			if readErr != nil {
				return
			}
			if (session.Purpose == agentsession.File || session.Purpose == agentsession.Transfer) && (frame.Type == "data" || frame.Type == "error") {
				if pending, ok := fileAudits.Receive(frame); ok && pending.record {
					outcome := agentFileOutcome(frame)
					message := "agent file operation completed"
					if outcome == "failed" {
						message = "agent file operation failed"
						if reason := agentFileReason(frame); reason != "" {
							message += ": " + reason
						}
					}
					audit.RecordBestEffort(request.Context(), h.Audit, audit.Event{UserID: user.ID, Username: user.Username, Role: user.Role, Action: pending.action, HostID: hostID, Target: firstNonEmpty(pending.target, session.ID), Outcome: outcome, Message: message})
				}
			}
			if session.Purpose == agentsession.RDP || session.Purpose == agentsession.VNC {
				if frame.Type == "data" {
					if writeBinary(ws, &writeMu, frame.Binary) != nil {
						return
					}
					if len(frame.Binary) > 0 {
						desktopActivated.Do(func() { activateDesktopStream(h.Desktop, user.ID, request.URL.Query().Get("desktopSessionId")) })
					}
					continue
				}
				// Desktop clients (RDP/VNC) speak a raw byte protocol. Internal
				// Agent control frames such as "opened" must never be serialized
				// onto that stream or noVNC will reject the connection before the
				// RFB greeting. Terminal control frames close the stream; an
				// opened acknowledgement is intentionally ignored while the raw
				// protocol continues over the same channel.
				if frame.Type == "error" || frame.Type == "closed" {
					return
				}
				continue
			}
			if frame.Purpose == string(agentsession.RDP) || frame.Purpose == string(agentsession.VNC) || frame.Purpose == string(agentsession.TCP) {
				if frame.Type == "data" {
					if writeBinary(ws, &writeMu, frame.Binary) != nil {
						return
					}
					continue
				}
			}
			if write(frame) != nil {
				return
			}
		}
	}()
	for {
		messageType, body, readErr := ws.ReadMessage()
		if readErr != nil {
			return
		}
		_ = ws.SetReadDeadline(time.Now().Add(90 * time.Second))
		if messageType == websocket.BinaryMessage && (session.Purpose == agentsession.RDP || session.Purpose == agentsession.VNC || session.Purpose == agentsession.TCP) {
			if err := channel.Send(protocol.TunnelFrame{Type: "data", SessionID: session.ID, Purpose: string(session.Purpose), Binary: append([]byte(nil), body...)}); err != nil {
				return
			}
			continue
		}
		var message struct {
			Type    string          `json:"type"`
			Data    string          `json:"data"`
			Request json.RawMessage `json:"request"`
			Cols    int             `json:"cols"`
			Rows    int             `json:"rows"`
		}
		if json.Unmarshal(body, &message) != nil {
			continue
		}
		switch message.Type {
		case "desktop":
			if session.Purpose != agentsession.RDP && session.Purpose != agentsession.VNC {
				return
			}
			payload, decodeErr := base64.StdEncoding.DecodeString(message.Data)
			if decodeErr != nil {
				return
			}
			if err := channel.Send(protocol.TunnelFrame{Type: "data", SessionID: session.ID, Purpose: string(session.Purpose), Binary: payload}); err != nil {
				return
			}
		case "tcp":
			if session.Purpose != agentsession.TCP {
				return
			}
			payload, decodeErr := base64.StdEncoding.DecodeString(message.Data)
			if decodeErr != nil {
				return
			}
			if err := channel.Send(protocol.TunnelFrame{Type: "data", SessionID: session.ID, Purpose: string(session.Purpose), Binary: payload}); err != nil {
				return
			}
		case "http":
			if session.Purpose != agentsession.HTTP || len(message.Request) == 0 {
				return
			}
			if err := channel.Send(protocol.TunnelFrame{Type: "data", SessionID: session.ID, Purpose: string(session.Purpose), Payload: message.Request}); err != nil {
				return
			}
		case "input":
			if session.Purpose != agentsession.Shell && session.Purpose != agentsession.PowerShell {
				return
			}
			if err := channel.Send(protocol.TunnelFrame{Type: "input", SessionID: session.ID, Payload: MarshalPayload(message.Data)}); err != nil {
				return
			}
		case "resize":
			if session.Purpose != agentsession.Shell && session.Purpose != agentsession.PowerShell {
				return
			}
			if message.Cols < 1 || message.Cols > 1000 || message.Rows < 1 || message.Rows > 1000 {
				if write(map[string]string{"type": "error", "error": "terminal resize is invalid"}) != nil {
					return
				}
				continue
			}
			if err := channel.Send(protocol.TunnelFrame{Type: "resize", SessionID: session.ID, Purpose: string(session.Purpose), Payload: MarshalPayload(struct {
				Cols int `json:"cols"`
				Rows int `json:"rows"`
			}{Cols: message.Cols, Rows: message.Rows})}); err != nil {
				return
			}
		case "file":
			if (session.Purpose != agentsession.File && session.Purpose != agentsession.Transfer) || len(message.Request) == 0 {
				return
			}
			if refused := h.refuseSensitive(hosts.User{ID: user.ID, Role: user.Role}, hostID, message.Request); refused != nil {
				if write(map[string]string{"type": "error", "error": refused.Error()}) != nil {
					return
				}
				continue
			}
			if !fileAudits.Enqueue(browserFileAudit(session.Purpose, message.Request)) {
				if write(map[string]string{"type": "error", "error": "too many file requests"}) != nil {
					return
				}
				continue
			}
			if err := channel.Send(protocol.TunnelFrame{Type: "data", SessionID: session.ID, Payload: message.Request}); err != nil {
				return
			}
		case "operation":
			if session.Purpose != agentsession.Operations || len(message.Request) == 0 {
				return
			}
			if err := channel.Send(protocol.TunnelFrame{Type: "data", SessionID: session.ID, Purpose: string(session.Purpose), Payload: message.Request}); err != nil {
				return
			}
		case "ping":
			if write(map[string]string{"type": "pong"}) != nil {
				return
			}
		case "close":
			return
		}
	}
}

func desktopPurposeAvailable(value protocol.RemoteDesktop, purpose agentsession.Purpose) bool {
	if purpose == agentsession.RDP && value.RDP != nil {
		return value.RDP.Supported && value.RDP.Listener
	}
	if purpose == agentsession.VNC && value.VNC != nil {
		return value.VNC.Supported && value.VNC.Listener
	}
	for _, item := range value.AvailableProtocols {
		if item == string(purpose) && value.Supported {
			return true
		}
	}
	return false
}

func writeBinary(ws *websocket.Conn, mu *sync.Mutex, payload []byte) error {
	mu.Lock()
	defer mu.Unlock()
	_ = ws.SetWriteDeadline(time.Now().Add(15 * time.Second))
	return ws.WriteMessage(websocket.BinaryMessage, payload)
}

func browserOrigin(request *http.Request) bool {
	origin := strings.TrimSpace(request.Header.Get("Origin"))
	if origin == "" {
		return true
	}
	if strings.EqualFold(origin, "null") {
		return false
	}
	value, err := http.NewRequest(http.MethodGet, origin, nil)
	return err == nil && (value.URL.Scheme == "http" || value.URL.Scheme == "https") && value.URL.Host == request.Host
}
func browserStatus(err error) int {
	if errors.Is(err, agentsession.ErrDenied) {
		return http.StatusForbidden
	}
	if errors.Is(err, agentsession.ErrOffline) {
		return http.StatusServiceUnavailable
	}
	return http.StatusBadRequest
}
func browserError(err error) string {
	if errors.Is(err, agentsession.ErrOffline) {
		return "agent is offline"
	}
	return "agent session is unavailable"
}

// refuseSensitive refuses a browser file request that names a credential
// file unless the user may manage the host.
func (h *BrowserHandler) refuseSensitive(user hosts.User, hostID string, payload json.RawMessage) error {
	var request protocol.FileRequest
	if json.Unmarshal(payload, &request) != nil {
		return errors.New("file request is invalid")
	}
	return fileaccess.CheckRead(func() bool {
		return hosts.RequireLevel(h.Levels, user, hostID, hosts.LevelManage) == nil
	}, fileaccess.RequestPaths(request.Path, request.Target, request.Paths)...)
}
