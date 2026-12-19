package agentclient

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"hash"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/fileaccess"
	"github.com/dapenginfo/server-panel-v4/internal/remote"
)

// Operations is the Agent-side implementation of fixed shell sessions. It
// never accepts executable paths or network targets from Panel frames.
type Operations struct {
	mu               sync.Mutex
	sessions         map[string]processSession
	fileSessions     map[string]struct{}
	fileQueues       map[string]*fileQueue
	opSessions       map[string]*opSession
	softwareSessions map[string]*softwareSession
	dockerSessions   map[string]*dockerSession
	databaseSessions map[string]*databaseSession
	uploads          map[string]*uploadSession
	desktops         map[string]*desktopSession
	desktopLeases    map[string]*desktopLease
	desktopPending   map[string]*pendingDesktop
	tcpSessions      map[string]*tcpSession
	httpSessions     map[string]httpSession
	files            fileaccess.Policy
	clipboardFiles   func(context.Context, string, []string) ([]string, error)
	targets          remote.TargetPolicy
	desktopTargets   remote.TargetPolicy
	// desktopDial is injectable only for lifecycle tests; production uses a
	// bounded net.Dialer so every provider socket is owned by the session.
	desktopDial func(context.Context, string) (net.Conn, error)
	// fileBroker, when set, serves file frames in the root broker; it reports
	// false when the host has no broker and the frame is served locally.
	fileBroker func(roots []string, frame protocol.TunnelFrame, send func(protocol.TunnelFrame) error) bool
	// brokerUploads remembers which uploads began in the broker so their
	// chunks follow them there.
	brokerUploads map[string]bool
	// adoptParent makes new files and directories take their parent's owner
	// and conventional modes; set only in the root broker.
	adoptParent bool
	// sharedOwner (root broker only, 0 when unset) owns entries created in
	// sticky shared directories such as /tmp, so the Agent can manage them.
	sharedOwner int
}

// AdoptParentOwnership is for the root broker: entries it creates belong to
// the directory's owner with 0644/0755 modes rather than root-only modes.
func (o *Operations) AdoptParentOwnership() { o.adoptParent = true }

// OwnSharedEntries hands entries the broker creates in sticky directories
// (e.g. /tmp) to uid; otherwise the sticky bit stops the Agent removing them.
func (o *Operations) OwnSharedEntries(uid int) { o.sharedOwner = uid }

func (o *Operations) ownShared(path string) {
	if o.sharedOwner <= 0 {
		return
	}
	if parent, err := os.Stat(filepath.Dir(path)); err == nil && parent.Mode()&os.ModeSticky != 0 {
		_ = os.Lchown(path, o.sharedOwner, -1)
	}
}

// UseFileBroker routes file requests through a privileged helper so a
// non-root Agent can manage the root-owned directories it is allowed to.
func (o *Operations) UseFileBroker(relay func(roots []string, frame protocol.TunnelFrame, send func(protocol.TunnelFrame) error) bool) {
	o.fileBroker = relay
}

// brokerServes decides whether a file request runs in the root broker: all of
// them, so the file manager sees what a root shell sees.
func (o *Operations) brokerServes(id string, request protocol.FileRequest) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	switch request.Action {
	case "capabilities", "drives", "clipboard.read", "clipboard.write":
		return false
	case "upload.chunk", "upload.finalize", "upload.cancel":
		return o.brokerUploads[id]
	}
	if request.Action == "upload.begin" {
		if o.brokerUploads == nil {
			o.brokerUploads = map[string]bool{}
		}
		o.brokerUploads[id] = true
	}
	return true
}

// ServeBrokerFile runs one forwarded file frame inside the broker process.
func (o *Operations) ServeBrokerFile(frame protocol.TunnelFrame, send func(protocol.TunnelFrame) error) {
	if frame.Type == "close" {
		o.close(frame.SessionID)
		return
	}
	o.mu.Lock()
	o.fileSessions[frame.SessionID] = struct{}{}
	o.mu.Unlock()
	o.file(frame, send)
}

type processSession struct {
	cancel   context.CancelFunc
	terminal terminalProcess
	flow     *outputFlow
}

type terminalProcess interface {
	io.ReadWriteCloser
	Resize(cols, rows int) error
	Wait() error
}
type uploadSession struct {
	path         string
	file         *os.File
	hash         hash.Hash
	size         int64
	written      int64
	nextSequence uint64
	created      bool
	// staged: path is the hidden file and target the real name (upload_staged.go).
	staged    bool
	target    string
	overwrite bool
}
const desktopWriteQueueSize = 128

type desktopSession struct {
	conn       net.Conn
	purpose    string
	generation uint64
	targetKey  string
	lease      *desktopLease
	ctx        context.Context
	cancel     context.CancelFunc
	writes     chan []byte
}
type desktopLease struct {
	done chan struct{}
	once sync.Once
}

type pendingDesktop struct {
	cancel     context.CancelFunc
	generation uint64
}

func (l *desktopLease) release() {
	if l != nil {
		l.once.Do(func() { close(l.done) })
	}
}

type tcpSession struct {
	conn net.Conn
}
type httpSession struct {
	baseURL string
	target  remote.ResolvedTarget
}
type softwareSession struct {
	cancel context.CancelFunc
	queue  chan protocol.TunnelFrame
}
type dockerSession struct {
	ctx    context.Context
	cancel context.CancelFunc
}
type databaseSession struct {
	ctx    context.Context
	cancel context.CancelFunc
}

const (
	desktopChunkSize = 256 * 1024
	// Uploads and downloads stream in chunks and never sit in memory whole,
	// so the cap only guards against nonsense sizes (B4-03, 2026-11
	// inspection: 256 MiB left no way to move a 1 GB file).
	maxAgentTransferBytes = 64 << 30
	// maxUploadChunk keeps one chunk's frame (base64 in JSON) under the
	// tunnel's 1 MiB frame limit; maxDownloadChunk is what one download
	// frame carries.
	maxUploadChunk   = 512 << 10
	maxDownloadChunk = 256 << 10
)

func NewOperations(policy fileaccess.Policy) *Operations {
	desktopPolicy := remote.DefaultTargetPolicy()
	// Desktop LAN mode is still bounded to private addresses and the fixed
	// RDP/VNC ports; it is separate from the generic TCP policy so opening a
	// desktop cannot become an arbitrary browser TCP proxy.
	desktopPolicy.AllowPrivate = true
	desktopPolicy.AllowedPorts = []remote.PortRange{{Min: 3389, Max: 3389}, {Min: 5900, Max: 5901}}
	return &Operations{sessions: map[string]processSession{}, fileSessions: map[string]struct{}{}, fileQueues: map[string]*fileQueue{}, opSessions: map[string]*opSession{}, softwareSessions: map[string]*softwareSession{}, dockerSessions: map[string]*dockerSession{}, databaseSessions: map[string]*databaseSession{}, uploads: map[string]*uploadSession{}, desktops: map[string]*desktopSession{}, desktopLeases: map[string]*desktopLease{}, desktopPending: map[string]*pendingDesktop{}, tcpSessions: map[string]*tcpSession{}, httpSessions: map[string]httpSession{}, files: policy, targets: remote.DefaultTargetPolicy(), desktopTargets: desktopPolicy, clipboardFiles: nativeClipboardFiles}
}

func (o *Operations) Handle(parent context.Context, frame protocol.TunnelFrame, send func(protocol.TunnelFrame) error) {
	if parent == nil {
		parent = context.Background()
	}
	switch frame.Type {
	case "open":
		if frame.Purpose == "http" {
			o.httpOpen(parent, frame, send)
			return
		}
		if frame.Purpose == "tcp" {
			go o.tcpOpen(parent, frame, send)
			return
		}
		if frame.Purpose == "file" || frame.Purpose == "transfer" {
			o.mu.Lock()
			o.fileSessions[frame.SessionID] = struct{}{}
			o.mu.Unlock()
			_ = send(protocol.TunnelFrame{Type: "opened", SessionID: frame.SessionID})
			return
		}
		if frame.Purpose == "software" {
			workerContext, cancel := context.WithCancel(parent)
			session := &softwareSession{cancel: cancel, queue: make(chan protocol.TunnelFrame, 16)}
			o.mu.Lock()
			if previous := o.softwareSessions[frame.SessionID]; previous != nil {
				previous.cancel()
			}
			o.softwareSessions[frame.SessionID] = session
			o.mu.Unlock()
			go o.runSoftwareSession(workerContext, session, send)
			_ = send(protocol.TunnelFrame{Type: "opened", SessionID: frame.SessionID, Purpose: frame.Purpose})
			return
		}
		if frame.Purpose == string(protocolPurposeInventory) {
			_ = send(protocol.TunnelFrame{Type: "opened", SessionID: frame.SessionID, Purpose: frame.Purpose})
			return
		}
		if frame.Purpose == string(protocolPurposeDocker) {
			dockerContext, cancel := context.WithCancel(parent)
			session := &dockerSession{ctx: dockerContext, cancel: cancel}
			o.mu.Lock()
			if previous := o.dockerSessions[frame.SessionID]; previous != nil {
				previous.cancel()
			}
			o.dockerSessions[frame.SessionID] = session
			o.mu.Unlock()
			_ = send(protocol.TunnelFrame{Type: "opened", SessionID: frame.SessionID, Purpose: frame.Purpose})
			return
		}
		if frame.Purpose == string(protocolPurposeDatabase) {
			databaseContext, cancel := context.WithCancel(parent)
			session := &databaseSession{ctx: databaseContext, cancel: cancel}
			o.mu.Lock()
			if previous := o.databaseSessions[frame.SessionID]; previous != nil {
				previous.cancel()
			}
			o.databaseSessions[frame.SessionID] = session
			o.mu.Unlock()
			_ = send(protocol.TunnelFrame{Type: "opened", SessionID: frame.SessionID, Purpose: frame.Purpose})
			return
		}
		if frame.Purpose == string(protocolPurposeRDP) || frame.Purpose == string(protocolPurposeVNC) {
			o.desktopOpen(parent, frame, send)
			return
		}
		if frame.Purpose == string(protocolPurposeOperations) {
			o.operationOpen(parent, frame, send)
			return
		}
		o.open(parent, frame, send)
	case "input":
		o.input(frame, send)
	case "ack":
		o.ack(frame)
	case "resize":
		o.resize(frame, send)
	case "data":
		if o.httpData(parent, frame, send) {
			return
		}
		if o.tcpData(frame, send) {
			return
		}
		if o.desktopData(frame, send) {
			return
		}
		if frame.Purpose == string(protocolPurposeOperations) {
			o.operation(frame, send)
			return
		}
		if frame.Purpose == "software" {
			o.enqueueSoftware(frame, send)
			return
		}
		if frame.Purpose == string(protocolPurposeInventory) {
			o.inventory(frame, send)
			return
		}
		if frame.Purpose == string(protocolPurposeDocker) {
			go o.docker(frame, send)
			return
		}
		if frame.Purpose == string(protocolPurposeDatabase) {
			go o.database(frame, send)
			return
		}
		o.file(frame, send)
	case "close":
		o.closeWithGeneration(frame.SessionID, frame.Generation)
		o.tcpClose(frame.SessionID)
	case "error", "closed", "opened", "pong":
		return
	default:
		_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Error: "unsupported agent operation frame"})
	}
}

type desktopPurpose string

const (
	protocolPurposeRDP        desktopPurpose = "rdp"
	protocolPurposeVNC        desktopPurpose = "vnc"
	protocolPurposeOperations desktopPurpose = "operations"
)

type tcpOpenRequest struct {
	Target string `json:"target"`
	// Mode "lan" lets an administrator's port-forward rule reach private
	// addresses on the host's network (still never public or metadata).
	Mode string `json:"mode,omitempty"`
}

type desktopOpenRequest struct {
	Target string `json:"target"`
	Mode   string `json:"mode,omitempty"`
}

func (o *Operations) tcpOpen(parent context.Context, frame protocol.TunnelFrame, send func(protocol.TunnelFrame) error) {
	var request tcpOpenRequest
	if json.Unmarshal(frame.Payload, &request) != nil || strings.TrimSpace(request.Target) == "" {
		_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Purpose: "tcp", Error: "tcp target is required"})
		return
	}
	policy := o.targets
	mode := strings.ToLower(strings.TrimSpace(request.Mode))
	if mode == "lan" || mode == "lan-udp" {
		policy.AllowPrivate = true
	}
	// "udp"/"lan-udp" relay datagrams: one tunnel frame carries one datagram.
	network := "tcp"
	if mode == "udp" || mode == "lan-udp" {
		network = "udp"
	}
	target, err := policy.ValidateTarget(parent, request.Target)
	if err != nil {
		_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Purpose: "tcp", Error: "tcp target denied"})
		return
	}
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	conn, err := dialer.DialContext(parent, network, remote.FormatTarget(target))
	if err != nil {
		_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Purpose: "tcp", Error: "tcp target unavailable"})
		return
	}
	state := &tcpSession{conn: conn}
	o.mu.Lock()
	if old := o.tcpSessions[frame.SessionID]; old != nil {
		_ = old.conn.Close()
	}
	o.tcpSessions[frame.SessionID] = state
	o.mu.Unlock()
	opened := protocol.TunnelFrame{Type: "opened", SessionID: frame.SessionID, Purpose: "tcp"}
	if network == "udp" {
		// Acknowledge datagram mode so the Panel can tell an Agent that
		// silently opened a TCP stream (older versions) apart.
		opened.Payload = []byte(`{"proto":"udp"}`)
	}
	if err := send(opened); err != nil {
		o.tcpCloseIf(frame.SessionID, state)
		return
	}
	go func() {
		buf := make([]byte, 64*1024)
		for {
			n, readErr := conn.Read(buf)
			if n > 0 {
				if send(protocol.TunnelFrame{Type: "data", SessionID: frame.SessionID, Purpose: "tcp", Binary: append([]byte(nil), buf[:n]...)}) != nil {
					break
				}
			}
			if readErr != nil {
				break
			}
		}
		o.tcpCloseIf(frame.SessionID, state)
		_ = send(protocol.TunnelFrame{Type: "closed", SessionID: frame.SessionID, Purpose: "tcp"})
	}()
}

func (o *Operations) tcpData(frame protocol.TunnelFrame, send func(protocol.TunnelFrame) error) bool {
	o.mu.Lock()
	state := o.tcpSessions[frame.SessionID]
	o.mu.Unlock()
	if state == nil || state.conn == nil {
		return false
	}
	payload := frame.Binary
	if len(payload) == 0 {
		payload = frame.Payload
	}
	if len(payload) == 0 {
		return true
	}
	if _, err := state.conn.Write(payload); err != nil {
		_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Purpose: "tcp", Error: "tcp write failed"})
		o.tcpCloseIf(frame.SessionID, state)
	}
	return true
}

func (o *Operations) tcpClose(sessionID string) {
	o.mu.Lock()
	state := o.tcpSessions[sessionID]
	delete(o.tcpSessions, sessionID)
	o.mu.Unlock()
	if state != nil && state.conn != nil {
		_ = state.conn.Close()
	}
}

// tcpCloseIf prevents a reader from an older connection from closing a newer
// connection that reused the same logical session ID.
func (o *Operations) tcpCloseIf(sessionID string, expected *tcpSession) {
	o.mu.Lock()
	if o.tcpSessions[sessionID] != expected {
		o.mu.Unlock()
		return
	}
	delete(o.tcpSessions, sessionID)
	o.mu.Unlock()
	if expected != nil && expected.conn != nil {
		_ = expected.conn.Close()
	}
}

type httpOpenRequest struct {
	Target string `json:"target"`
	Scheme string `json:"scheme,omitempty"`
}
type httpRequest struct {
	Method  string            `json:"method"`
	Path    string            `json:"path,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
	Body    []byte            `json:"body,omitempty"`
}

func (o *Operations) httpOpen(parent context.Context, frame protocol.TunnelFrame, send func(protocol.TunnelFrame) error) {
	var request httpOpenRequest
	if json.Unmarshal(frame.Payload, &request) != nil || strings.TrimSpace(request.Target) == "" {
		_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Purpose: "http", Error: "http target is required"})
		return
	}
	resolved, err := o.targets.ValidateTarget(parent, request.Target)
	if err != nil {
		_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Purpose: "http", Error: "http target denied"})
		return
	}
	scheme := strings.ToLower(strings.TrimSpace(request.Scheme))
	if scheme == "" {
		scheme = "http"
	}
	if scheme != "http" && scheme != "https" {
		_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Purpose: "http", Error: "http scheme is not allowed"})
		return
	}
	o.mu.Lock()
	o.httpSessions[frame.SessionID] = httpSession{baseURL: scheme + "://" + request.Target, target: resolved}
	o.mu.Unlock()
	_ = send(protocol.TunnelFrame{Type: "opened", SessionID: frame.SessionID, Purpose: "http"})
}

func (o *Operations) httpData(parent context.Context, frame protocol.TunnelFrame, send func(protocol.TunnelFrame) error) bool {
	o.mu.Lock()
	session := o.httpSessions[frame.SessionID]
	o.mu.Unlock()
	if session.baseURL == "" || !session.target.Address.IsValid() {
		return false
	}
	var request httpRequest
	if json.Unmarshal(frame.Payload, &request) != nil {
		_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Purpose: "http", Error: "invalid http request"})
		return true
	}
	method := strings.ToUpper(strings.TrimSpace(request.Method))
	switch method {
	case http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodHead, http.MethodOptions:
	default:
		_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Purpose: "http", Error: "http method is not allowed"})
		return true
	}
	path := request.Path
	if path == "" {
		path = "/"
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	req, err := http.NewRequestWithContext(parent, method, session.baseURL+path, bytes.NewReader(request.Body))
	if err != nil {
		_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Purpose: "http", Error: "http request is invalid"})
		return true
	}
	for key, value := range request.Headers {
		if strings.EqualFold(key, "Host") || strings.EqualFold(key, "Authorization") || strings.EqualFold(key, "Cookie") {
			continue
		}
		req.Header.Set(key, value)
	}
	// Pin the request to the address validated during open. Using the hostname
	// in the URL preserves HTTP Host and HTTPS SNI while the custom dialer
	// prevents a second DNS lookup from defeating the rebinding check.
	transport := &http.Transport{
		ForceAttemptHTTP2: true,
		TLSClientConfig:   &tls.Config{MinVersion: tls.VersionTLS12},
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{Timeout: 10 * time.Second}).DialContext(ctx, "tcp", remote.FormatTarget(session.target))
		},
	}
	response, err := (&http.Client{
		Timeout:       30 * time.Second,
		Transport:     transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}).Do(req)
	if err != nil {
		_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Purpose: "http", Error: "http target unavailable"})
		return true
	}
	defer response.Body.Close()
	headers := map[string]string{}
	for key, values := range response.Header {
		if len(values) > 0 {
			headers[key] = values[0]
		}
	}
	_ = send(protocol.TunnelFrame{Type: "headers", SessionID: frame.SessionID, Purpose: "http", Payload: protocolPayload(map[string]any{"status": response.StatusCode, "headers": headers})})
	buf := make([]byte, 64*1024)
	for {
		n, readErr := response.Body.Read(buf)
		if n > 0 {
			if send(protocol.TunnelFrame{Type: "data", SessionID: frame.SessionID, Purpose: "http", Binary: append([]byte(nil), buf[:n]...)}) != nil {
				break
			}
		}
		if readErr != nil {
			break
		}
	}
	_ = send(protocol.TunnelFrame{Type: "end", SessionID: frame.SessionID, Purpose: "http"})
	return true
}

func (o *Operations) desktopOpen(parent context.Context, frame protocol.TunnelFrame, send func(protocol.TunnelFrame) error) {
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithCancel(parent)
	pending := &pendingDesktop{cancel: cancel, generation: frame.Generation}
	o.mu.Lock()
	previousPending := o.desktopPending[frame.SessionID]
	previousDesktop := o.desktops[frame.SessionID]
	o.mu.Unlock()
	if previousPending != nil {
		previousPending.cancel()
	}
	if previousDesktop != nil {
		o.close(frame.SessionID)
	}
	o.mu.Lock()
	if o.desktopPending == nil {
		o.desktopPending = map[string]*pendingDesktop{}
	}
	o.desktopPending[frame.SessionID] = pending
	o.mu.Unlock()
	go func() {
		defer func() {
			o.mu.Lock()
			if o.desktopPending[frame.SessionID] == pending {
				delete(o.desktopPending, frame.SessionID)
			}
			o.mu.Unlock()
		}()
		o.desktopOpenWithContext(ctx, cancel, frame, send)
	}()
}

func (o *Operations) desktopOpenWithContext(ctx context.Context, cancel context.CancelFunc, frame protocol.TunnelFrame, send func(protocol.TunnelFrame) error) {
	request := desktopOpenRequest{}
	if len(frame.Payload) > 0 && json.Unmarshal(frame.Payload, &request) != nil {
		_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Generation: frame.Generation, Purpose: frame.Purpose, Error: "desktop target is invalid"})
		return
	}
	if strings.TrimSpace(request.Target) == "" {
		if frame.Purpose == string(protocolPurposeRDP) {
			request.Target = "127.0.0.1:3389"
		} else {
			request.Target = "127.0.0.1:5900"
		}
	}
	policy := o.targets
	if strings.EqualFold(strings.TrimSpace(request.Mode), "lan") {
		policy = o.desktopTargets
	}
	target, targetErr := policy.ValidateTarget(ctx, request.Target)
	if targetErr != nil {
		_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Generation: frame.Generation, Purpose: frame.Purpose, Error: "desktop target is not allowed"})
		return
	}
	if frame.Purpose == string(protocolPurposeRDP) && target.Port != 3389 {
		_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Generation: frame.Generation, Purpose: frame.Purpose, Error: "RDP target port is not allowed"})
		return
	}
	if frame.Purpose == string(protocolPurposeVNC) && target.Port != 5900 && target.Port != 5901 {
		_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Generation: frame.Generation, Purpose: frame.Purpose, Error: "VNC target port is not allowed"})
		return
	}
	targetKey := frame.Purpose + "\x00" + remote.FormatTarget(target)
	lease, leaseErr := o.acquireDesktopLease(ctx, targetKey)
	if leaseErr != nil {
		cancel()
		if ctx.Err() == nil {
			_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Generation: frame.Generation, Purpose: frame.Purpose, Error: "DESKTOP_BUSY"})
		}
		return
	}
	dial := o.desktopDial
	if dial == nil {
		dialer := &net.Dialer{Timeout: 5 * time.Second}
		dial = func(ctx context.Context, address string) (net.Conn, error) {
			if frame.Purpose == string(protocolPurposeVNC) && target.Port == builtinDesktopPort && isLoopbackTarget(target.Host) {
				if available, _ := builtinDesktopAvailable(); available {
					return dialBuiltinDesktop(ctx)
				}
			}
			return dialer.DialContext(ctx, "tcp", address)
		}
	}
	conn, err := dial(ctx, remote.FormatTarget(target))
	if err != nil {
		o.releaseDesktopLease(targetKey, lease)
		cancel()
		message := "DESKTOP_UNAVAILABLE"
		if frame.Purpose == string(protocolPurposeRDP) {
			message = "RDP_SERVICE_DOWN"
		} else {
			message = "VNC_LISTENER_MISSING"
		}
		_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Generation: frame.Generation, Purpose: frame.Purpose, Error: message})
		return
	}
	if ctx.Err() != nil {
		_ = conn.Close()
		o.releaseDesktopLease(targetKey, lease)
		cancel()
		return
	}
	writes := make(chan []byte, desktopWriteQueueSize)
	o.mu.Lock()
	o.desktops[frame.SessionID] = &desktopSession{conn: conn, purpose: frame.Purpose, generation: frame.Generation, targetKey: targetKey, lease: lease, ctx: ctx, cancel: cancel, writes: writes}
	o.mu.Unlock()
	if err := send(protocol.TunnelFrame{Type: "opened", SessionID: frame.SessionID, Generation: frame.Generation, Purpose: frame.Purpose}); err != nil {
		o.closeWithGeneration(frame.SessionID, frame.Generation)
		return
	}
	// Dedicated per-session writer keeps slow local desktop sockets from
	// stalling the single Agent tunnel receive loop and other sessions.
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case payload := <-writes:
				if _, err := conn.Write(payload); err != nil {
					if ctx.Err() == nil {
						_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Generation: frame.Generation, Purpose: frame.Purpose, Error: "desktop write failed"})
						o.closeWithGeneration(frame.SessionID, frame.Generation)
					}
					return
				}
			}
		}
	}()
	go func() {
		finished := make(chan struct{})
		go func() {
			select {
			case <-ctx.Done():
				_ = conn.Close()
			case <-finished:
			}
		}()
		buf := make([]byte, desktopChunkSize)
		for {
			n, readErr := conn.Read(buf)
			if n > 0 {
				if send(protocol.TunnelFrame{Type: "data", SessionID: frame.SessionID, Generation: frame.Generation, Purpose: frame.Purpose, Binary: append([]byte(nil), buf[:n]...)}) != nil {
					break
				}
			}
			if readErr != nil {
				break
			}
		}
		close(finished)
		o.closeWithGeneration(frame.SessionID, frame.Generation)
		_ = send(protocol.TunnelFrame{Type: "closed", SessionID: frame.SessionID, Generation: frame.Generation, Purpose: frame.Purpose})
	}()
}
func (o *Operations) desktopData(frame protocol.TunnelFrame, send func(protocol.TunnelFrame) error) bool {
	o.mu.Lock()
	session := o.desktops[frame.SessionID]
	o.mu.Unlock()
	if session == nil {
		return false
	}
	if frame.Generation != 0 && session.generation != 0 && frame.Generation != session.generation {
		return true
	}
	if len(frame.Binary) == 0 {
		return true
	}
	if session.writes == nil {
		if _, err := session.conn.Write(frame.Binary); err != nil {
			_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Generation: session.generation, Purpose: session.purpose, Error: "desktop write failed"})
		}
		return true
	}
	if session.ctx != nil && session.ctx.Err() != nil {
		return true
	}
	payload := append([]byte(nil), frame.Binary...)
	select {
	case <-session.ctx.Done():
		return true
	case session.writes <- payload:
		return true
	default:
		_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Generation: session.generation, Purpose: session.purpose, Error: "desktop write queue full"})
		o.closeWithGeneration(frame.SessionID, session.generation)
		return true
	}
}

func (o *Operations) releaseDesktopLease(targetKey string, lease *desktopLease) {
	if lease == nil {
		return
	}
	o.mu.Lock()
	if o.desktopLeases[targetKey] == lease {
		delete(o.desktopLeases, targetKey)
	}
	o.mu.Unlock()
	lease.release()
}

func (o *Operations) acquireDesktopLease(ctx context.Context, targetKey string) (*desktopLease, error) {
	for {
		o.mu.Lock()
		if o.desktopLeases == nil {
			o.desktopLeases = map[string]*desktopLease{}
		}
		lease := o.desktopLeases[targetKey]
		if lease == nil {
			lease = &desktopLease{done: make(chan struct{})}
			o.desktopLeases[targetKey] = lease
			o.mu.Unlock()
			return lease, nil
		}
		wait := lease.done
		o.mu.Unlock()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-wait:
		}
	}
}

func (o *Operations) file(frame protocol.TunnelFrame, send func(protocol.TunnelFrame) error) {
	var request protocol.FileRequest
	if json.Unmarshal(frame.Payload, &request) != nil {
		_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Error: "file request is invalid"})
		return
	}
	o.mu.Lock()
	_, active := o.fileSessions[frame.SessionID]
	o.mu.Unlock()
	if !active {
		_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Error: "file session is unavailable"})
		return
	}
	if o.fileBroker != nil && o.brokerServes(frame.SessionID, request) && o.fileBroker(o.files.AllowedRoots, frame, send) {
		return
	}
	path := ""
	if request.Action != "capabilities" && request.Action != "drives" && request.Action != "clipboard.read" && request.Action != "clipboard.write" && request.Action != "upload.chunk" && request.Action != "upload.finalize" && request.Action != "upload.cancel" {
		var resolveErr error
		switch request.Action {
		case "delete", "delete_tree", "rmdir", "rename", "move", "chmod":
			// These act on the entry itself: a symlink is removed or renamed,
			// its target is left alone.
			path, resolveErr = o.files.ResolveEntry(request.Path)
		default:
			path, resolveErr = o.files.Resolve(request.Path)
		}
		if resolveErr != nil {
			_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Error: "file path is denied"})
			return
		}
		switch request.Action {
		case "delete", "delete_tree", "rmdir", "rename", "move":
			if fileaccess.Protected(path) {
				_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Error: "this is a system directory and cannot be deleted or moved here"})
				return
			}
		}
	}
	if request.Action == "read" || request.Action == "write" || request.Action == "chmod" || request.Action == "rename" || request.Action == "move" || strings.HasPrefix(request.Action, "upload.") {
		fileaccess.EditMutex.Lock()
		defer fileaccess.EditMutex.Unlock()
	}
	var result any
	switch request.Action {
	case "clipboard.read", "clipboard.write":
		entries, err := o.fileClipboard(request)
		if err != nil {
			_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Error: err.Error()})
			return
		}
		result = map[string]any{"success": true, "action": request.Action, "entries": entries}
	case "capabilities":
		result = map[string]any{"revision": true, "chmod": runtime.GOOS != "windows", "writeConcurrency": "executor-process", "externalWriterCAS": false, "atomicReplacement": runtime.GOOS != "windows", "noReplaceMove": runtime.GOOS == "linux" || runtime.GOOS == "windows", "archive": true, "deleteTree": true, "dirSize": true, "clipboardFiles": runtime.GOOS == "windows", "stagedUpload": true, "uploadChunk": maxUploadChunk, "maxTransfer": int64(maxAgentTransferBytes), "downloadSegments": true}
	case "chmod":
		mode, err := fileaccess.PermissionMode(request.Mode)
		if err == nil && runtime.GOOS == "windows" {
			err = errors.New("Unix permissions are unsupported")
		}
		if err == nil {
			info, checkErr := os.Lstat(path)
			if checkErr != nil || info.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky|os.ModeSymlink) != 0 || o.isFileRoot(path) {
				err = errors.New("permission scope is denied")
			} else {
				err = os.Chmod(path, os.FileMode(mode))
			}
		}
		info, statErr := os.Lstat(path)
		if err != nil || statErr != nil || info.Mode().Perm() != os.FileMode(mode) {
			_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Error: "permission change failed or is unsupported"})
			return
		}
		result = map[string]any{"success": true, "mode": fileaccess.PermissionMetadata(info.Mode())}
	case "drives":
		result = o.drives()
	case "stat":
		info, readErr := os.Stat(path)
		if readErr != nil {
			_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Error: "file stat failed"})
			return
		}
		result = protocol.FileEntry{Name: info.Name(), Path: path, Directory: info.IsDir(), Size: info.Size(), ModifiedAt: info.ModTime().UTC().Format(time.RFC3339Nano), Mode: agentEntryMode(info)}
	case "dirsize":
		if runtime.GOOS == "linux" && fileaccess.VirtualTree(path) {
			result = map[string]any{"success": true, "size": 0, "files": 0, "partial": false, "virtual": true}
			break
		}
		counter := fileaccess.NewDirSizeCounter(time.Now())
		_ = filepath.WalkDir(path, func(name string, entry fs.DirEntry, walkErr error) error {
			if runtime.GOOS == "linux" && entry != nil && entry.IsDir() && fileaccess.VirtualTree(name) {
				return fs.SkipDir
			}
			var info fs.FileInfo
			if entry != nil {
				info, _ = entry.Info()
			}
			if !counter.Add(info, walkErr, time.Now()) {
				return fs.SkipAll
			}
			return nil
		})
		size := counter.Result()
		result = map[string]any{"success": true, "size": size.Size, "files": size.Files, "partial": size.Partial}
	case "list":
		entries, readErr := os.ReadDir(path)
		if readErr != nil {
			message := "file list failed"
			if errors.Is(readErr, os.ErrNotExist) {
				message = "file list failed: the directory does not exist"
			}
			_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Error: message})
			return
		}
		values := make([]protocol.FileEntry, 0, len(entries))
		for _, entry := range entries {
			info, _ := entry.Info()
			size := int64(0)
			if info != nil {
				size = info.Size()
			}
			modified := ""
			if info != nil {
				modified = info.ModTime().UTC().Format(time.RFC3339Nano)
			}
			full := filepath.Join(path, entry.Name())
			item := protocol.FileEntry{Name: entry.Name(), Path: full, Directory: entry.IsDir(), Size: size, ModifiedAt: modified, Mode: agentEntryMode(info)}
			markSymlink(&item, full, entry.Type())
			values = append(values, item)
		}
		result = values
	case "search":
		query := strings.TrimSpace(request.Target)
		if query == "" || len(query) > 128 {
			_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Error: "search query is invalid"})
			return
		}
		values := make([]protocol.FileEntry, 0, 200)
		visited := 0
		_ = filepath.Walk(path, func(candidate string, info os.FileInfo, walkErr error) error {
			visited++
			if len(values) >= 200 || visited > 50000 {
				return filepath.SkipAll
			}
			if walkErr != nil {
				return nil
			}
			if info != nil && strings.Contains(strings.ToLower(info.Name()), strings.ToLower(query)) {
				item := protocol.FileEntry{Name: info.Name(), Path: candidate, Directory: info.IsDir(), Size: info.Size(), ModifiedAt: info.ModTime().UTC().Format(time.RFC3339Nano), Mode: agentEntryMode(info)}
				markSymlink(&item, candidate, info.Mode())
				values = append(values, item)
			}
			return nil
		})
		result = values
	case "read":
		if request.Length <= 0 || request.Length > 256<<10 {
			request.Length = 256 << 10
		}
		file, readErr := os.Open(path)
		if readErr != nil {
			_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Error: fileFailure("read", readErr)})
			return
		}
		if request.Offset > 0 {
			_, readErr = file.Seek(request.Offset, io.SeekStart)
		}
		data := make([]byte, request.Length)
		count, copyErr := file.Read(data)
		_ = file.Close()
		if readErr != nil || copyErr != nil && copyErr != io.EOF {
			_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Error: fileFailure("read", errors.Join(readErr, copyErr))})
			return
		}
		payload := map[string]any{"content": string(data[:count]), "offset": request.Offset, "length": count, "eof": count < int(request.Length), "revision": fileaccess.Revision(data[:count]), "concurrency": "executor-process", "externalWriterCAS": false}
		// Text in another encoding loses its bytes as a string; the raw bytes
		// let the panel's editor detect and show it.
		if !utf8.Valid(data[:count]) {
			payload["raw"] = data[:count]
		}
		result = payload
	case "write":
		var data []byte
		if len(request.Data) == 0 || json.Unmarshal(request.Data, &data) != nil || len(data) > 256<<10 {
			_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Error: "file content is invalid"})
			return
		}
		if request.ExpectedRevision != "" {
			existing, err := os.Open(path)
			var previous []byte
			if err == nil {
				previous, err = io.ReadAll(io.LimitReader(existing, (256<<10)+1))
				_ = existing.Close()
			}
			if err != nil || len(previous) > 256<<10 || fileaccess.Revision(previous) != request.ExpectedRevision {
				_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Error: fileaccess.ErrConflict.Error()})
				return
			}
		}
		if err := guardedLocalWrite(path, data, request.ExpectedRevision); err != nil {
			_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Error: fileFailure("write", err)})
			return
		}
		if o.adoptParent && request.ExpectedRevision == "" {
			_ = adoptParent(path, false)
			o.ownShared(path)
		}
		result = map[string]any{"success": true, "size": len(data)}
	case "mkdir":
		_, statErr := os.Stat(path)
		if err := os.MkdirAll(path, 0700); err != nil {
			_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Error: "mkdir failed"})
			return
		}
		if o.adoptParent && errors.Is(statErr, fs.ErrNotExist) {
			_ = adoptParent(path, true)
			o.ownShared(path)
		}
		result = map[string]bool{"success": true}
	case "copy":
		target, targetErr := o.files.Resolve(request.Target)
		if targetErr != nil {
			_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Error: "target path is denied"})
			return
		}
		if _, statErr := os.Stat(target); statErr == nil {
			_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Error: "target already exists"})
			return
		}
		info, statErr := os.Stat(path)
		if statErr != nil || !info.Mode().IsRegular() || info.Size() > 256<<20 {
			_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Error: "file copy is invalid"})
			return
		}
		source, openErr := os.Open(path)
		if openErr != nil {
			_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Error: "file copy failed"})
			return
		}
		destination, createErr := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, info.Mode().Perm())
		if createErr == nil {
			_, createErr = io.Copy(destination, source)
			if closeErr := destination.Close(); createErr == nil {
				createErr = closeErr
			}
		}
		_ = source.Close()
		if createErr != nil {
			// A failed O_EXCL may refer to someone else's existing file.
			// Never delete that target as compensation.
			_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Error: "file copy failed"})
			return
		}
		o.ownShared(target)
		result = map[string]any{"success": true, "path": target, "size": info.Size()}
	case "delete":
		if err := os.Remove(path); err != nil {
			_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Error: "delete failed"})
			return
		}
		result = map[string]bool{"success": true}
	case "archive.create":
		// Path is the folder the sources live in; it decides brokering.
		if len(request.Paths) == 0 || len(request.Paths) > 1000 {
			_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Error: "archive sources are invalid"})
			return
		}
		sources := make([]string, 0, len(request.Paths))
		for _, candidate := range request.Paths {
			source, err := o.files.Resolve(candidate)
			if err != nil || o.isFileRoot(source) {
				_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Error: "archive source path is denied"})
				return
			}
			sources = append(sources, source)
		}
		target, targetErr := o.files.Resolve(request.Target)
		if targetErr != nil {
			_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Error: "target path is denied"})
			return
		}
		summary, err := fileaccess.CreateArchive(fileaccess.OSArchiveFS{}, sources, target)
		if err != nil {
			_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Error: "archive failed: " + err.Error()})
			return
		}
		if o.adoptParent {
			_ = adoptParent(target, false)
		}
		o.ownShared(target)
		result = map[string]any{"success": true, "path": target, "files": summary.Files, "dirs": summary.Dirs, "bytes": summary.Bytes, "skipped": summary.Skipped}
	case "archive.extract":
		target, targetErr := o.files.Resolve(request.Target)
		if targetErr != nil {
			_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Error: "target path is denied"})
			return
		}
		summary, err := fileaccess.ExtractArchive(fileaccess.OSArchiveFS{}, path, target)
		if err != nil {
			_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Error: "extract failed: " + err.Error()})
			return
		}
		if o.adoptParent {
			adoptTree(target)
		}
		o.ownShared(target)
		result = map[string]any{"success": true, "path": target, "files": summary.Files, "dirs": summary.Dirs, "bytes": summary.Bytes, "skipped": summary.Skipped}
	case "delete_tree":
		if o.isFileRoot(path) {
			_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Error: "root deletion is denied"})
			return
		}
		if _, statErr := os.Lstat(path); statErr != nil {
			_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Error: "data path does not exist"})
			return
		}
		if err := os.RemoveAll(path); err != nil {
			_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Error: "data deletion failed"})
			return
		}
		result = map[string]bool{"success": true}
	case "rmdir":
		if err := os.Remove(path); err != nil {
			_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Error: "directory removal failed"})
			return
		}
		result = map[string]bool{"success": true}
	case "rename", "move":
		target, targetErr := o.files.ResolveEntry(request.Target)
		if targetErr != nil {
			_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Error: "target path is denied"})
			return
		}
		if err := renameNoReplace(path, target); err != nil {
			_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Error: "move failed"})
			return
		}
		o.ownShared(target)
		result = map[string]string{"path": target}
	case "upload.begin":
		result = o.uploadBegin(frame.SessionID, path, request)
	case "upload.chunk":
		result = o.uploadChunk(frame.SessionID, request)
	case "upload.finalize":
		result = o.uploadFinalize(frame.SessionID, request)
	case "upload.cancel":
		result = o.uploadCancel(frame.SessionID)
	case "download":
		o.download(frame.SessionID, path, request, send)
		return
	default:
		_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Error: "file operation is unsupported"})
		return
	}
	_ = send(protocol.TunnelFrame{Type: "data", SessionID: frame.SessionID, Payload: protocolPayload(result)})
}

// drives lists the allowed roots, existing ones first: the file manager
// opens the first root, and a fresh server often has no /var/www yet.
func (o *Operations) drives() []string {
	existing, missing := []string{}, []string{}
	for _, root := range o.files.AllowedRoots {
		if info, err := os.Stat(root); err == nil && info.IsDir() {
			existing = append(existing, root)
		} else {
			missing = append(missing, root)
		}
	}
	return append(existing, missing...)
}

func (o *Operations) uploadBegin(id, path string, request protocol.FileRequest) any {
	o.mu.Lock()
	defer o.mu.Unlock()
	if request.Size < 0 || request.Size > maxAgentTransferBytes || request.Offset < 0 || request.Offset > maxAgentTransferBytes {
		return map[string]string{"error": "upload size is invalid"}
	}
	if old := o.uploads[id]; old != nil {
		_ = old.file.Close()
		delete(o.uploads, id)
	}
	if request.Staged {
		return o.stagedBegin(id, path, request)
	}
	flags := os.O_CREATE | os.O_WRONLY | os.O_EXCL
	if request.Offset > 0 {
		flags = os.O_RDWR
	}
	f, err := os.OpenFile(path, flags, 0600)
	if err != nil {
		switch {
		case errors.Is(err, fs.ErrExist):
			return map[string]string{"error": "upload target already exists"}
		case errors.Is(err, fs.ErrPermission):
			return map[string]string{"error": "upload begin failed: permission denied"}
		}
		return map[string]string{"error": "upload begin failed"}
	}
	h := sha256.New()
	if request.Offset > 0 {
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			_ = f.Close()
			return map[string]string{"error": "upload resume failed"}
		}
		prefix := make([]byte, 64*1024)
		var left = request.Offset
		for left > 0 {
			n := int64(len(prefix))
			if n > left {
				n = left
			}
			got, readErr := f.Read(prefix[:n])
			if readErr != nil && readErr != io.EOF {
				_ = f.Close()
				return map[string]string{"error": "upload resume failed"}
			}
			_, _ = h.Write(prefix[:got])
			left -= int64(got)
			if got == 0 {
				break
			}
		}
		if left != 0 {
			_ = f.Close()
			return map[string]string{"error": "upload offset is invalid"}
		}
	}
	if _, err := f.Seek(request.Offset, io.SeekStart); err != nil {
		_ = f.Close()
		return map[string]string{"error": "upload seek failed"}
	}
	o.uploads[id] = &uploadSession{path: path, file: f, hash: h, size: request.Size, written: request.Offset, created: request.Offset == 0}
	return map[string]any{"success": true, "action": "upload.begin", "path": path, "size": request.Size, "offset": request.Offset}
}

func (o *Operations) uploadChunk(id string, request protocol.FileRequest) any {
	var data []byte
	if len(request.Data) > 0 && json.Unmarshal(request.Data, &data) != nil {
		return map[string]string{"error": "upload chunk is invalid"}
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	u := o.uploads[id]
	if u == nil {
		return map[string]string{"error": "upload session unavailable"}
	}
	if request.Offset != u.written {
		return map[string]string{"error": "upload offset is invalid"}
	}
	if request.Sequence != u.nextSequence {
		return map[string]string{"error": "upload sequence is invalid"}
	}
	if len(data) > maxUploadChunk {
		return map[string]string{"error": "upload chunk exceeds protocol limit"}
	}
	next := request.Offset + int64(len(data))
	if next < request.Offset || next > maxAgentTransferBytes || (u.size > 0 && next > u.size) {
		_ = u.file.Close()
		_ = os.Remove(u.path)
		delete(o.uploads, id)
		return map[string]string{"error": "upload size is invalid"}
	}
	if _, err := u.file.Write(data); err != nil {
		return map[string]string{"error": "upload write failed"}
	}
	u.hash.Write(data)
	u.written = next
	u.nextSequence++
	return map[string]any{"success": true, "action": "upload.chunk", "sequence": request.Sequence, "offset": request.Offset, "size": len(data)}
}

func (o *Operations) uploadFinalize(id string, request protocol.FileRequest) any {
	o.mu.Lock()
	u := o.uploads[id]
	if u != nil {
		delete(o.uploads, id)
	}
	o.mu.Unlock()
	if u == nil {
		return map[string]string{"error": "upload session unavailable"}
	}
	cleanupOrphan := func() {
		if u.staged || u.created {
			_ = os.Remove(u.path)
		}
	}
	if err := u.file.Sync(); err != nil {
		_ = u.file.Close()
		cleanupOrphan()
		return map[string]string{"error": "upload synchronization failed"}
	}
	if err := u.file.Close(); err != nil {
		cleanupOrphan()
		return map[string]string{"error": "upload close failed"}
	}
	info, err := os.Stat(u.path)
	if err != nil {
		cleanupOrphan()
		return map[string]string{"error": "upload finalize failed"}
	}
	file, openErr := os.Open(u.path)
	if openErr != nil {
		cleanupOrphan()
		return map[string]string{"error": "upload verification read failed"}
	}
	digest := sha256.New()
	verifiedSize, copyErr := io.Copy(digest, file)
	closeErr := file.Close()
	if copyErr != nil || closeErr != nil || verifiedSize != info.Size() {
		cleanupOrphan()
		return map[string]string{"error": "upload verification failed"}
	}
	checksum := hex.EncodeToString(digest.Sum(nil))
	if request.Checksum != "" && !strings.EqualFold(strings.TrimSpace(request.Checksum), checksum) {
		cleanupOrphan()
		return map[string]string{"error": "upload checksum mismatch"}
	}
	if u.size > 0 && (u.written != u.size || info.Size() != u.size) {
		return map[string]string{"error": "upload size mismatch"}
	}
	if u.staged {
		return o.stagedFinalize(u, info.Size(), checksum)
	}
	if o.adoptParent && u.created {
		_ = adoptParent(u.path, false)
		o.ownShared(u.path)
	}
	return map[string]any{"success": true, "action": "upload.finalize", "path": u.path, "size": info.Size(), "checksum": checksum}
}

func (o *Operations) isFileRoot(candidate string) bool {
	candidate = filepath.Clean(candidate)
	for _, root := range o.files.AllowedRoots {
		if candidate == filepath.Clean(root) {
			return true
		}
	}
	return false
}

func (o *Operations) uploadCancel(id string) any {
	o.mu.Lock()
	u := o.uploads[id]
	if u != nil {
		delete(o.uploads, id)
	}
	o.mu.Unlock()
	if u == nil {
		return map[string]string{"error": "upload session unavailable"}
	}
	_ = u.file.Close()
	if !u.created {
		return map[string]any{"success": true, "action": "upload.cancel", "path": u.path, "partialRetained": true}
	}
	if err := os.Remove(u.path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return map[string]string{"error": "upload cancel failed"}
	}
	return map[string]any{"success": true, "action": "upload.cancel", "path": u.path}
}

func (o *Operations) download(id, path string, request protocol.FileRequest, send func(protocol.TunnelFrame) error) {
	f, err := os.Open(path)
	if err != nil {
		_ = send(protocol.TunnelFrame{Type: "error", SessionID: id, Error: "download open failed"})
		return
	}
	defer f.Close()
	if request.Offset < 0 {
		_ = send(protocol.TunnelFrame{Type: "error", SessionID: id, Error: "download offset is invalid"})
		return
	}
	if _, err = f.Seek(request.Offset, io.SeekStart); err != nil {
		_ = send(protocol.TunnelFrame{Type: "error", SessionID: id, Error: "download seek failed"})
		return
	}
	info, statErr := f.Stat()
	if statErr != nil {
		_ = send(protocol.TunnelFrame{Type: "error", SessionID: id, Error: "download stat failed"})
		return
	}
	if request.Offset > info.Size() || info.Size()-request.Offset > maxAgentTransferBytes {
		_ = send(protocol.TunnelFrame{Type: "error", SessionID: id, Error: "download exceeds maximum size"})
		return
	}
	length := request.Length
	if length <= 0 {
		length = 64 * 1024
	}
	if length > maxDownloadChunk {
		length = maxDownloadChunk
	}
	buf := make([]byte, length)
	sequence := request.Sequence
	offset := request.Offset
	remaining := info.Size() - request.Offset
	digest := sha256.New()
	for {
		if remaining <= 0 {
			after, err := f.Stat()
			if err != nil || after.Size() != info.Size() || !after.ModTime().Equal(info.ModTime()) {
				_ = send(protocol.TunnelFrame{Type: "error", SessionID: id, Error: "download source changed during transfer"})
				return
			}
			_ = send(protocol.TunnelFrame{Type: "data", SessionID: id, Payload: protocolPayload(map[string]any{"action": "download.finalize", "sequence": sequence, "size": offset - request.Offset, "checksum": hex.EncodeToString(digest.Sum(nil))})})
			return
		}
		if request.Limit > 0 && offset-request.Offset >= request.Limit {
			// The reader asks for the next part when it has room for it.
			_ = send(protocol.TunnelFrame{Type: "data", SessionID: id, Payload: protocolPayload(map[string]any{"action": "download.segment", "sequence": sequence, "offset": offset, "size": info.Size(), "modified": info.ModTime().UnixNano()})})
			return
		}
		// The panel stopped listening: the rest would only fill the tunnel.
		o.mu.Lock()
		_, open := o.fileSessions[id]
		o.mu.Unlock()
		if !open {
			return
		}
		if int64(len(buf)) > remaining {
			buf = buf[:int(remaining)]
		}
		n, readErr := f.Read(buf)
		if n > 0 {
			_, _ = digest.Write(buf[:n])
			payload := protocol.FileRequest{Action: "download.chunk", Sequence: sequence, Offset: offset, Data: mustJSON(buf[:n])}
			if send(protocol.TunnelFrame{Type: "data", SessionID: id, Sequence: sequence, Payload: protocolPayload(payload)}) != nil {
				return
			}
			sequence++
			offset += int64(n)
			remaining -= int64(n)
		}
		if errors.Is(readErr, io.EOF) && remaining > 0 {
			_ = send(protocol.TunnelFrame{Type: "error", SessionID: id, Error: "download source changed or was truncated"})
			return
		}
		if readErr != nil {
			_ = send(protocol.TunnelFrame{Type: "error", SessionID: id, Error: "download read failed"})
			return
		}
	}
}

func mustJSON(value []byte) json.RawMessage { raw, _ := json.Marshal(value); return raw }

func (o *Operations) open(parent context.Context, frame protocol.TunnelFrame, send func(protocol.TunnelFrame) error) {
	if frame.SessionID == "" || (frame.Purpose != "shell" && frame.Purpose != "powershell") {
		_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Error: "unsupported shell purpose"})
		return
	}
	if frame.Purpose == "powershell" && runtime.GOOS != "windows" {
		_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Error: "PowerShell is available only on Windows Agents"})
		return
	}
	ctx, cancel := context.WithCancel(parent)
	o.mu.Lock()
	if _, exists := o.sessions[frame.SessionID]; exists {
		o.mu.Unlock()
		cancel()
		_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Error: "shell session already exists"})
		return
	}
	o.sessions[frame.SessionID] = processSession{cancel: cancel}
	o.mu.Unlock()
	// A Linux shell is root's login shell from the root broker when one is
	// installed; otherwise (and for PowerShell/Windows) the Agent's own shell.
	var terminal terminalProcess
	var err error
	if frame.Purpose == "shell" {
		var handled bool
		if terminal, handled, err = openRootTerminal(ctx, 80, 24); !handled {
			terminal, err = nil, nil
		}
	}
	if terminal == nil && err == nil {
		command, args := fixedShell(frame.Purpose)
		terminal, err = startTerminal(ctx, command, args, 80, 24)
	}
	if err != nil {
		o.failOpen(frame.SessionID, send)
		return
	}
	if ctx.Err() != nil {
		_ = terminal.Close()
		o.failOpen(frame.SessionID, send)
		return
	}
	flow := newOutputFlow()
	context.AfterFunc(ctx, flow.close)
	o.mu.Lock()
	o.sessions[frame.SessionID] = processSession{cancel: cancel, terminal: terminal, flow: flow}
	o.mu.Unlock()
	_ = send(protocol.TunnelFrame{Type: "opened", SessionID: frame.SessionID, Payload: terminalFlowOffer})
	outputDone := make(chan struct{})
	go func() {
		o.copyOutput(frame.SessionID, terminal, send, flow)
		close(outputDone)
	}()
	go func() {
		err := terminal.Wait()
		// A PTY is not guaranteed to report EOF when its child exits (Linux may
		// keep the master read blocked until the descriptor is closed). Give the
		// reader a bounded drain window so final bytes are emitted, then close
		// the descriptor to unblock it and release the session deterministically.
		select {
		case <-outputDone:
		case <-time.After(2 * time.Second):
			_ = terminal.Close()
			flow.close()
			<-outputDone
		}
		o.finish(frame.SessionID, send, err)
	}()
}

func fixedShell(purpose string) (string, []string) {
	if purpose == "powershell" {
		return powershellExecutable(), []string{"-NoLogo", "-NoProfile", "-NonInteractive", "-NoExit", "-Command", "-"}
	}
	if runtime.GOOS == "windows" {
		// Windows terminals open PowerShell (interactive over ConPTY, UTF-8);
		// cmd stays one command away.
		return powershellExecutable(), nil
	}
	return "/bin/sh", []string{"-i"}
}

func powershellExecutable() string {
	systemRoot := os.Getenv("SystemRoot")
	if systemRoot == "" {
		systemRoot = `C:\Windows`
	}
	return filepath.Join(systemRoot, "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
}
func (o *Operations) input(frame protocol.TunnelFrame, send func(protocol.TunnelFrame) error) {
	var text string
	if json.Unmarshal(frame.Payload, &text) != nil {
		_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Error: "shell input is invalid"})
		return
	}
	o.mu.Lock()
	session, ok := o.sessions[frame.SessionID]
	o.mu.Unlock()
	if !ok || session.terminal == nil {
		_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Error: "shell session is unavailable"})
		return
	}
	if _, err := io.WriteString(session.terminal, text); err != nil {
		_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Error: "shell input failed"})
	}
}

func (o *Operations) resize(frame protocol.TunnelFrame, send func(protocol.TunnelFrame) error) {
	var dimensions struct {
		Cols int `json:"cols"`
		Rows int `json:"rows"`
	}
	if json.Unmarshal(frame.Payload, &dimensions) != nil || dimensions.Cols < 1 || dimensions.Cols > 1000 || dimensions.Rows < 1 || dimensions.Rows > 1000 {
		_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Error: "shell resize is invalid"})
		return
	}
	o.mu.Lock()
	session, ok := o.sessions[frame.SessionID]
	o.mu.Unlock()
	if !ok || session.terminal == nil {
		_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Error: "shell session is unavailable"})
		return
	}
	if err := session.terminal.Resize(dimensions.Cols, dimensions.Rows); err != nil {
		_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Error: "shell resize failed"})
	}
}

// terminalCoalesce is how long output is gathered before it is sent, and
// terminalFrameMax how much at most goes into one frame. A PTY returns a few
// bytes per read; sending each read as its own frame made `seq`/`cat` arrive
// at a few KB/s and kept printing for minutes after Ctrl+C (inspection T-01).
const (
	terminalCoalesce = 5 * time.Millisecond
	terminalFrameMax = 32 * 1024
)

func (o *Operations) copyOutput(id string, reader io.Reader, send func(protocol.TunnelFrame) error, flow *outputFlow) {
	// The reader runs ahead by a few chunks only: when sending stalls, the
	// PTY fills and the program writing to it waits (backpressure).
	chunks := make(chan []byte, 8)
	go func() {
		defer close(chunks)
		for {
			buffer := make([]byte, 16*1024)
			n, err := reader.Read(buffer)
			if n > 0 {
				chunks <- buffer[:n]
			}
			if err != nil {
				return
			}
		}
	}()
	pending := make([]byte, 0, terminalFrameMax+16*1024)
	flush := func(final bool) {
		complete := len(pending)
		if !final {
			complete = completeUTF8Prefix(pending)
		}
		if complete == 0 {
			return
		}
		flow.wait()
		sequence := flow.add(complete)
		_ = send(protocol.TunnelFrame{Type: "data", SessionID: id, Sequence: sequence, Payload: protocolPayload(string(pending[:complete]))})
		pending = append(pending[:0], pending[complete:]...)
	}
	for chunk := range chunks {
		pending = append(pending, chunk...)
		timer := time.NewTimer(terminalCoalesce)
	gather:
		for len(pending) < terminalFrameMax {
			select {
			case more, ok := <-chunks:
				if !ok {
					break gather
				}
				pending = append(pending, more...)
			case <-timer.C:
				break gather
			}
		}
		timer.Stop()
		flush(false)
	}
	flush(true)
}

func completeUTF8Prefix(value []byte) int {
	complete := 0
	for complete < len(value) {
		if !utf8.FullRune(value[complete:]) {
			break
		}
		_, size := utf8.DecodeRune(value[complete:])
		complete += size
	}
	return complete
}
func (o *Operations) finish(id string, send func(protocol.TunnelFrame) error, _ error) {
	o.close(id)
	_ = send(protocol.TunnelFrame{Type: "closed", SessionID: id})
}

// terminalReadyTimeout bounds how long a Windows terminal may take to reach
// its first prompt; the browser waits longer than this.
const terminalReadyTimeout = 75 * time.Second

func (o *Operations) failOpen(id string, send func(protocol.TunnelFrame) error) {
	_ = send(protocol.TunnelFrame{Type: "error", SessionID: id, Error: "shell process could not be started"})
	o.finish(id, send, nil)
}
func (o *Operations) close(id string) {
	o.closeWithGeneration(id, 0)
}

func (o *Operations) hasPlainSessionLocked(id string) bool {
	if _, ok := o.sessions[id]; ok {
		return true
	}
	if _, ok := o.softwareSessions[id]; ok {
		return true
	}
	if _, ok := o.dockerSessions[id]; ok {
		return true
	}
	if _, ok := o.databaseSessions[id]; ok {
		return true
	}
	if _, ok := o.uploads[id]; ok {
		return true
	}
	if _, ok := o.fileSessions[id]; ok {
		return true
	}
	if _, ok := o.fileQueues[id]; ok {
		return true
	}
	if _, ok := o.opSessions[id]; ok {
		return true
	}
	if _, ok := o.brokerUploads[id]; ok {
		return true
	}
	_, ok := o.httpSessions[id]
	return ok
}

func (o *Operations) closeWithGeneration(id string, generation uint64) {
	o.mu.Lock()
	session := o.sessions[id]
	software := o.softwareSessions[id]
	docker := o.dockerSessions[id]
	database := o.databaseSessions[id]
	upload := o.uploads[id]
	desktop := o.desktops[id]
	pending := o.desktopPending[id]
	// A generation tells a desktop's reconnects apart. Every other session closes
	// by its id, whatever generation the panel's close frame carries.
	plain := o.hasPlainSessionLocked(id)
	if generation != 0 && !plain {
		if desktop != nil && desktop.generation != 0 && desktop.generation != generation {
			o.mu.Unlock()
			return
		}
		if desktop == nil && (pending == nil || pending.generation != 0 && pending.generation != generation) {
			o.mu.Unlock()
			return
		}
	}
	var cancelPending *pendingDesktop
	if pending != nil && (generation == 0 || pending.generation == 0 || pending.generation == generation) {
		delete(o.desktopPending, id)
		cancelPending = pending
	}
	if generation != 0 && !plain && desktop == nil && cancelPending == nil {
		o.mu.Unlock()
		return
	}
	_, fileSession := o.fileSessions[id]
	queue := o.fileQueues[id]
	delete(o.fileQueues, id)
	op := o.opSessions[id]
	delete(o.opSessions, id)
	delete(o.brokerUploads, id)
	delete(o.httpSessions, id)
	delete(o.sessions, id)
	delete(o.fileSessions, id)
	delete(o.softwareSessions, id)
	delete(o.dockerSessions, id)
	delete(o.databaseSessions, id)
	delete(o.uploads, id)
	delete(o.desktops, id)
	if desktop != nil && desktop.lease != nil && o.desktopLeases[desktop.targetKey] == desktop.lease {
		delete(o.desktopLeases, desktop.targetKey)
	}
	o.mu.Unlock()
	if queue != nil {
		close(queue.done)
	}
	if op != nil {
		op.cancel()
	}
	if fileSession && o.fileBroker != nil {
		// Release any upload the broker still holds for this session.
		go o.fileBroker(o.files.AllowedRoots, protocol.TunnelFrame{Type: "close", SessionID: id}, func(protocol.TunnelFrame) error { return nil })
	}
	if session.terminal != nil {
		_ = session.terminal.Close()
	}
	if session.cancel != nil {
		session.cancel()
	}
	if software != nil {
		software.cancel()
	}
	if docker != nil {
		docker.cancel()
	}
	if database != nil {
		database.cancel()
	}
	if upload != nil {
		_ = upload.file.Close()
		if !upload.staged && upload.created {
			_ = os.Remove(upload.path)
		}
	}
	if desktop != nil {
		if desktop.cancel != nil {
			desktop.cancel()
		}
		_ = desktop.conn.Close()
		if desktop.lease != nil {
			desktop.lease.release()
		}
	}
	if cancelPending != nil {
		cancelPending.cancel()
	}
}
func protocolPayload(value any) json.RawMessage { raw, _ := json.Marshal(value); return raw }

// markSymlink fills in what the file manager shows for a symbolic link: that
// it is one, where it points, and Directory when it points at a directory so
// it opens like one. Listing and search share it so both show links alike.
func markSymlink(item *protocol.FileEntry, full string, mode os.FileMode) {
	if mode&os.ModeSymlink == 0 {
		return
	}
	item.Symlink = true
	item.Target, _ = os.Readlink(full)
	if resolved, err := os.Stat(full); err == nil && resolved.IsDir() {
		item.Directory = true
	}
}

func agentEntryMode(info os.FileInfo) string {
	if info == nil || runtime.GOOS == "windows" {
		return ""
	}
	return fileaccess.PermissionMetadata(info.Mode())
}

func isLoopbackTarget(host string) bool {
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return ip != nil && ip.IsLoopback()
}
