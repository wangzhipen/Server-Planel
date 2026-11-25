package agenttunnel

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent"
	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/agentsession"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/remote"
	"github.com/gorilla/websocket"
)

type browserAgents struct{}

type browserDesktop struct {
	mu       sync.Mutex
	sessions map[string]remote.Session
	closed   []string
}

func (d *browserDesktop) Get(userID, id string) (remote.Session, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	session, ok := d.sessions[id]
	if !ok || session.UserID != userID {
		return remote.Session{}, errors.New("desktop session unavailable")
	}
	return session, nil
}

func (d *browserDesktop) Activate(userID, id string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	session := d.sessions[id]
	if session.UserID == userID {
		session.Status = "connected"
		d.sessions[id] = session
	}
}

func (d *browserDesktop) Close(id string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.closed = append(d.closed, id)
}

func (d *browserDesktop) Closed(id string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, closed := range d.closed {
		if closed == id {
			return true
		}
	}
	return false
}

func (d *browserDesktop) ClosedCount() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.closed)
}

type browserAuditSink struct {
	mu     sync.Mutex
	events []browserAuditEvent
}

type browserAuditEvent struct{ action, target, message string }

func (s *browserAuditSink) Record(_ context.Context, event audit.Event) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events = append(s.events, browserAuditEvent{action: event.Action, target: event.Target, message: event.Message})
	return nil
}

func (s *browserAuditSink) Has(action string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, event := range s.events {
		if event.action == action {
			return true
		}
	}
	return false
}

func (s *browserAuditSink) HasOutcome(action, outcome string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, event := range s.events {
		if event.action == action && strings.Contains(event.message, outcome) {
			return true
		}
	}
	return false
}

func (s *browserAuditSink) Contains(value string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, event := range s.events {
		if strings.Contains(event.target, value) || strings.Contains(event.message, value) {
			return true
		}
	}
	return false
}

func (browserAgents) Authenticate(_ context.Context, agentID, credential, hostID string) (agent.Record, error) {
	if agentID != "agent-1" || hostID != "host-1" || credential != "credential" {
		return agent.Record{}, agent.ErrUnauthorized
	}
	return agent.Record{AgentID: agentID, HostID: hostID, Status: "online"}, nil
}
func (browserAgents) ByHost(_ context.Context, hostID string) (agent.Record, error) {
	if hostID != "host-1" {
		return agent.Record{}, agent.ErrHostUnavailable
	}
	return agent.Record{AgentID: "agent-1", HostID: hostID, Status: "online"}, nil
}

func TestBrowserToAgentPowerShellChannelKeepsHostAndSessionBound(t *testing.T) {
	store := auth.NewMemoryStore()
	store.AddUser(auth.User{ID: "operator", Username: "operator", Role: "member", Password: "password", Enabled: true})
	authService := auth.NewService(store, time.Hour)
	resolver := hosts.NewAccessResolver(hosts.NewMemoryRepository(hosts.Host{ID: "host-1", ConnectionMode: "agent", Enabled: true}), map[string][]string{"operator": {"host-1"}})
	agents := browserAgents{}
	sessions := agentsession.New(resolver, agents)
	tunnel := New(agents, sessions)
	mux := http.NewServeMux()
	mux.Handle("/agent", tunnel)
	mux.Handle("/browser", &BrowserHandler{Auth: authService, Sessions: sessions, Tunnel: tunnel})
	server := httptest.NewServer(mux)
	defer server.Close()
	base := "ws" + strings.TrimPrefix(server.URL, "http")
	agentWS, _, err := websocket.DefaultDialer.Dial(base+"/agent?agentId=agent-1&hostId=host-1", http.Header{"Authorization": []string{"Agent credential"}})
	if err != nil {
		t.Fatalf("connect Agent: %v", err)
	}
	waitAgentOnline(t, tunnel, "agent-1")
	defer agentWS.Close()
	go func() {
		var open protocol.TunnelFrame
		if agentWS.ReadJSON(&open) != nil || open.Type != "open" {
			return
		}
		_ = agentWS.WriteJSON(protocol.TunnelFrame{Type: "opened", SessionID: open.SessionID})
		var input protocol.TunnelFrame
		if agentWS.ReadJSON(&input) != nil || input.Type != "input" {
			return
		}
		var text string
		_ = json.Unmarshal(input.Payload, &text)
		_ = agentWS.WriteJSON(protocol.TunnelFrame{Type: "data", SessionID: input.SessionID, Payload: MarshalPayload("echo:" + text)})
	}()
	login, _, err := authService.Login(context.Background(), "operator", "password")
	if err != nil {
		t.Fatal(err)
	}
	headers := http.Header{}
	headers.Add("Cookie", (&http.Cookie{Name: browserSessionCookie, Value: login.Token}).String())
	browserWS, _, err := websocket.DefaultDialer.Dial(base+"/browser?hostId=host-1&purpose=powershell", headers)
	if err != nil {
		t.Fatalf("connect browser: %v", err)
	}
	defer browserWS.Close()
	_ = browserWS.SetReadDeadline(time.Now().Add(2 * time.Second))
	var opened protocol.TunnelFrame
	if err = browserWS.ReadJSON(&opened); err != nil || opened.Type != "opened" {
		t.Fatalf("opened=%#v err=%v", opened, err)
	}
	if err = browserWS.WriteJSON(map[string]string{"type": "input", "data": "中文命令"}); err != nil {
		t.Fatal(err)
	}
	var output protocol.TunnelFrame
	if err = browserWS.ReadJSON(&output); err != nil {
		t.Fatal(err)
	}
	var text string
	_ = json.Unmarshal(output.Payload, &text)
	if output.Type != "data" || text != "echo:中文命令" {
		t.Fatalf("output=%#v text=%q", output, text)
	}
}

func TestBrowserFileRequestPreservesAuthorizedSessionAndProtocolFields(t *testing.T) {
	store := auth.NewMemoryStore()
	store.AddUser(auth.User{ID: "operator", Username: "operator", Role: "member", Password: "password", Enabled: true})
	authService := auth.NewService(store, time.Hour)
	resolver := hosts.NewAccessResolver(hosts.NewMemoryRepository(hosts.Host{ID: "host-1", ConnectionMode: "agent", Enabled: true}, hosts.Host{ID: "host-2", ConnectionMode: "agent", Enabled: true}), map[string][]string{"operator": {"host-1"}})
	agents := browserAgents{}
	sessions := agentsession.New(resolver, agents)
	tunnel := New(agents, sessions)
	auditSink := &browserAuditSink{}
	mux := http.NewServeMux()
	mux.Handle("/agent", tunnel)
	mux.Handle("/browser", &BrowserHandler{Auth: authService, Sessions: sessions, Tunnel: tunnel, Audit: auditSink})
	server := httptest.NewServer(mux)
	defer server.Close()
	base := "ws" + strings.TrimPrefix(server.URL, "http")
	agentWS, _, err := websocket.DefaultDialer.Dial(base+"/agent?agentId=agent-1&hostId=host-1", http.Header{"Authorization": []string{"Agent credential"}})
	if err != nil {
		t.Fatal(err)
	}
	waitAgentOnline(t, tunnel, "agent-1")
	defer agentWS.Close()
	requestSeen := make(chan protocol.FileRequest, 1)
	go func() {
		var open protocol.TunnelFrame
		if agentWS.ReadJSON(&open) != nil {
			return
		}
		_ = agentWS.WriteJSON(protocol.TunnelFrame{Type: "opened", SessionID: open.SessionID})
		for index := 0; index < 2; index++ {
			var data protocol.TunnelFrame
			if agentWS.ReadJSON(&data) != nil {
				return
			}
			var request protocol.FileRequest
			_ = json.Unmarshal(data.Payload, &request)
			requestSeen <- request
			if index == 0 {
				_ = agentWS.WriteJSON(protocol.TunnelFrame{Type: "data", SessionID: data.SessionID, Payload: MarshalPayload([]protocol.FileEntry{{Name: "a.txt", Path: "/safe/a.txt"}})})
			} else {
				_ = agentWS.WriteJSON(protocol.TunnelFrame{Type: "error", SessionID: data.SessionID, Error: "file deletion failed"})
			}
		}
	}()
	login, _, err := authService.Login(context.Background(), "operator", "password")
	if err != nil {
		t.Fatal(err)
	}
	headers := http.Header{"Cookie": []string{(&http.Cookie{Name: browserSessionCookie, Value: login.Token}).String()}}
	browserWS, _, err := websocket.DefaultDialer.Dial(base+"/browser?hostId=host-1&purpose=file", headers)
	if err != nil {
		t.Fatal(err)
	}
	defer browserWS.Close()
	var opened protocol.TunnelFrame
	if err = browserWS.ReadJSON(&opened); err != nil || opened.Type != "opened" {
		t.Fatalf("opened=%#v err=%v", opened, err)
	}
	if err = browserWS.WriteJSON(map[string]any{"type": "file", "request": protocol.FileRequest{Action: "list", Path: "/safe"}}); err != nil {
		t.Fatal(err)
	}
	select {
	case request := <-requestSeen:
		if request.Action != "list" || request.Path != "/safe" {
			t.Fatalf("request=%#v", request)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Agent did not receive file request")
	}
	deadline := time.Now().Add(2 * time.Second)
	for (!auditSink.Has("file.agent.session.open") || !auditSink.HasOutcome("file.agent.list", "completed")) && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if !auditSink.Has("file.agent.session.open") || !auditSink.HasOutcome("file.agent.list", "completed") || auditSink.Contains("/safe") {
		t.Fatalf("file audit must be present and path-free: %#v", auditSink.events)
	}
	if err = browserWS.WriteJSON(map[string]any{"type": "file", "request": protocol.FileRequest{Action: "delete", Path: "/safe/a.txt"}}); err != nil {
		t.Fatal(err)
	}
	select {
	case request := <-requestSeen:
		if request.Action != "delete" {
			t.Fatalf("second request=%#v", request)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Agent did not receive second file request")
	}
	deadline = time.Now().Add(2 * time.Second)
	for !auditSink.HasOutcome("file.agent.delete", "failed") && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if !auditSink.HasOutcome("file.agent.delete", "failed") {
		t.Fatalf("failed file operation audit missing: %#v", auditSink.events)
	}
	denied, response, err := websocket.DefaultDialer.Dial(base+"/browser?hostId=host-2&purpose=file", headers)
	if denied != nil {
		denied.Close()
	}
	if err == nil || response == nil || response.StatusCode != http.StatusForbidden {
		t.Fatalf("denied file session status=%v err=%v", response, err)
	}
	deniedDesktop, desktopResponse, err := websocket.DefaultDialer.Dial(base+"/browser?hostId=host-2&purpose=vnc", headers)
	if deniedDesktop != nil {
		deniedDesktop.Close()
	}
	if err == nil || desktopResponse == nil || desktopResponse.StatusCode != http.StatusForbidden {
		t.Fatalf("denied desktop session status=%v err=%v", desktopResponse, err)
	}
}

func TestBrowserSessionAuditActionCoversAllPurposes(t *testing.T) {
	for purpose, want := range map[agentsession.Purpose]string{
		agentsession.Shell:      "terminal.agent.shell.session",
		agentsession.PowerShell: "terminal.agent.powershell.session",
		agentsession.File:       "file.agent.session",
		agentsession.Transfer:   "transfer.agent.session",
		agentsession.Operations: "host.operations.agent.session",
		agentsession.Software:   "software.agent.session",
		agentsession.RDP:        "remote_desktop.session",
		agentsession.VNC:        "remote_desktop.session",
	} {
		if got := browserSessionAuditAction(purpose); got != want {
			t.Fatalf("purpose %q audit action = %q, want %q", purpose, got, want)
		}
	}
	if got := browserSessionAuditAction("unknown"); got != "" {
		t.Fatalf("unknown purpose audit action = %q", got)
	}
}

func TestBrowserDesktopSessionRejectsMissingForgedAndMismatchedSessions(t *testing.T) {
	store := auth.NewMemoryStore()
	store.AddUser(auth.User{ID: "operator", Username: "operator", Role: "member", Password: "password", Enabled: true})
	authService := auth.NewService(store, time.Hour)
	resolver := hosts.NewAccessResolver(hosts.NewMemoryRepository(hosts.Host{ID: "host-1", ConnectionMode: "agent", Enabled: true}), map[string][]string{"operator": {"host-1"}})
	agents := browserAgents{}
	sessions := agentsession.New(resolver, agents)
	desktop := &browserDesktop{sessions: map[string]remote.Session{
		"valid-vnc":   {ID: "valid-vnc", UserID: "operator", HostID: "host-1", Protocol: remote.ProtocolVNC},
		"wrong-host":  {ID: "wrong-host", UserID: "operator", HostID: "other", Protocol: remote.ProtocolVNC},
		"wrong-proto": {ID: "wrong-proto", UserID: "operator", HostID: "host-1", Protocol: remote.ProtocolRDP},
	}}
	mux := http.NewServeMux()
	mux.Handle("/browser", &BrowserHandler{Auth: authService, Sessions: sessions, Tunnel: New(agents, sessions), Agents: agents, Desktop: desktop})
	server := httptest.NewServer(mux)
	defer server.Close()
	login, _, err := authService.Login(context.Background(), "operator", "password")
	if err != nil {
		t.Fatal(err)
	}
	headers := http.Header{"Cookie": []string{(&http.Cookie{Name: browserSessionCookie, Value: login.Token}).String()}}
	base := "ws" + strings.TrimPrefix(server.URL, "http") + "/browser?hostId=host-1&purpose=vnc"
	for _, query := range []string{"", "&desktopSessionId=forged", "&desktopSessionId=wrong-host", "&desktopSessionId=wrong-proto"} {
		connection, response, dialErr := websocket.DefaultDialer.Dial(base+query, headers)
		if connection != nil {
			connection.Close()
		}
		if dialErr == nil || response == nil || response.StatusCode != http.StatusForbidden {
			t.Fatalf("desktop query %q status=%v err=%v", query, response, dialErr)
		}
	}
	if desktop.ClosedCount() != 0 {
		t.Fatalf("rejected desktop sessions must not be closed: %#v", desktop.closed)
	}
}

type desktopBrowserAgents struct{ browserAgents }

func (desktopBrowserAgents) ByHost(_ context.Context, hostID string) (agent.Record, error) {
	if hostID != "host-1" {
		return agent.Record{}, agent.ErrHostUnavailable
	}
	return agent.Record{AgentID: "agent-1", HostID: hostID, Status: "online", Identity: protocol.Identity{RemoteDesktop: protocol.RemoteDesktop{Supported: true, AvailableProtocols: []string{"vnc"}}}}, nil
}

func TestBrowserDesktopSessionClosesWhenBrowserWebSocketCloses(t *testing.T) {
	store := auth.NewMemoryStore()
	store.AddUser(auth.User{ID: "operator", Username: "operator", Role: "member", Password: "password", Enabled: true})
	authService := auth.NewService(store, time.Hour)
	resolver := hosts.NewAccessResolver(hosts.NewMemoryRepository(hosts.Host{ID: "host-1", ConnectionMode: "agent", Enabled: true}), map[string][]string{"operator": {"host-1"}})
	agents := desktopBrowserAgents{}
	sessions := agentsession.New(resolver, agents)
	tunnel := New(agents, sessions)
	desktop := &browserDesktop{sessions: map[string]remote.Session{"valid-vnc": {ID: "valid-vnc", UserID: "operator", HostID: "host-1", Protocol: remote.ProtocolVNC}}}
	mux := http.NewServeMux()
	mux.Handle("/agent", tunnel)
	mux.Handle("/browser", &BrowserHandler{Auth: authService, Sessions: sessions, Tunnel: tunnel, Agents: agents, Desktop: desktop})
	server := httptest.NewServer(mux)
	defer server.Close()
	base := "ws" + strings.TrimPrefix(server.URL, "http")
	agentWS, _, err := websocket.DefaultDialer.Dial(base+"/agent?agentId=agent-1&hostId=host-1", http.Header{"Authorization": []string{"Agent credential"}})
	if err != nil {
		t.Fatal(err)
	}
	waitAgentOnline(t, tunnel, "agent-1")
	defer agentWS.Close()
	openSeen := make(chan string, 1)
	go func() {
		var open protocol.TunnelFrame
		if agentWS.ReadJSON(&open) == nil {
			_ = agentWS.WriteJSON(protocol.TunnelFrame{Type: "opened", SessionID: open.SessionID, Purpose: string(agentsession.VNC)})
			openSeen <- open.SessionID
		}
	}()
	login, _, err := authService.Login(context.Background(), "operator", "password")
	if err != nil {
		t.Fatal(err)
	}
	headers := http.Header{"Cookie": []string{(&http.Cookie{Name: browserSessionCookie, Value: login.Token}).String()}}
	browserWS, _, err := websocket.DefaultDialer.Dial(base+"/browser?hostId=host-1&purpose=vnc&desktopSessionId=valid-vnc", headers)
	if err != nil {
		t.Fatal(err)
	}
	var sessionID string
	select {
	case sessionID = <-openSeen:
	case <-time.After(2 * time.Second):
		t.Fatal("Agent did not receive desktop open")
	}
	if current, _ := desktop.Get("operator", "valid-vnc"); current.Status == "connected" {
		t.Fatal("open acknowledgement marked desktop connected before protocol data")
	}
	// Desktop control frames are internal and must not be sent as JSON to a
	// raw RFB/noVNC client. The first browser message is the Agent's binary
	// protocol data.
	if err = agentWS.WriteJSON(protocol.TunnelFrame{Type: "data", SessionID: sessionID, Purpose: string(agentsession.VNC), Binary: []byte("RFB 003.008\n")}); err != nil {
		browserWS.Close()
		t.Fatalf("agent data write error=%v", err)
	}
	_ = browserWS.SetReadDeadline(time.Now().Add(2 * time.Second))
	messageType, body, readErr := browserWS.ReadMessage()
	if readErr != nil || messageType != websocket.BinaryMessage || string(body) != "RFB 003.008\n" {
		browserWS.Close()
		t.Fatalf("desktop data type=%d body=%q err=%v", messageType, body, readErr)
	}
	activatedDeadline := time.Now().Add(time.Second)
	for time.Now().Before(activatedDeadline) {
		current, _ := desktop.Get("operator", "valid-vnc")
		if current.Status == "connected" {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if current, _ := desktop.Get("operator", "valid-vnc"); current.Status != "connected" {
		t.Fatal("real protocol data did not activate desktop state")
	}
	_ = browserWS.Close()
	deadline := time.Now().Add(2 * time.Second)
	for !desktop.Closed("valid-vnc") && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if !desktop.Closed("valid-vnc") {
		t.Fatal("browser close did not release desktop session")
	}
}

// hostConnectionsShim mirrors hostconnection.Manager.OpenAgent: configure
// runs between session creation and the Agent open frame.
type hostConnectionsShim struct {
	sessions *agentsession.Manager
	tunnel   *Manager
}

func (h hostConnectionsShim) OpenAgent(ctx context.Context, user hosts.User, hostID string, purpose agentsession.Purpose, configure ...func(*agentsession.Session)) (agentsession.Session, *Channel, error) {
	session, err := h.sessions.Open(ctx, user, hostID, purpose)
	if err != nil {
		return agentsession.Session{}, nil, err
	}
	for _, apply := range configure {
		apply(&session)
	}
	channel, err := h.tunnel.OpenContext(ctx, session)
	return session, channel, err
}

func (h hostConnectionsShim) CloseAgent(sessionID string) {
	h.tunnel.Close(sessionID)
	h.sessions.Close(sessionID)
}

func TestBrowserDesktopOpenFrameCarriesResolvedTargetThroughHostConnections(t *testing.T) {
	store := auth.NewMemoryStore()
	store.AddUser(auth.User{ID: "operator", Username: "operator", Role: "member", Password: "password", Enabled: true})
	authService := auth.NewService(store, time.Hour)
	resolver := hosts.NewAccessResolver(hosts.NewMemoryRepository(hosts.Host{ID: "host-1", ConnectionMode: "agent", Enabled: true}), map[string][]string{"operator": {"host-1"}})
	agents := desktopBrowserAgents{}
	sessions := agentsession.New(resolver, agents)
	tunnel := New(agents, sessions)
	desktop := &browserDesktop{sessions: map[string]remote.Session{"builtin-vnc": {ID: "builtin-vnc", UserID: "operator", HostID: "host-1", Protocol: remote.ProtocolVNC, Target: "127.0.0.1:5901", TargetSpec: remote.DesktopTarget{Mode: remote.TargetLocal}}}}
	mux := http.NewServeMux()
	mux.Handle("/agent", tunnel)
	mux.Handle("/browser", &BrowserHandler{Auth: authService, Sessions: sessions, Tunnel: tunnel, Agents: agents, Desktop: desktop, HostConnections: hostConnectionsShim{sessions: sessions, tunnel: tunnel}})
	server := httptest.NewServer(mux)
	defer server.Close()
	base := "ws" + strings.TrimPrefix(server.URL, "http")
	agentWS, _, err := websocket.DefaultDialer.Dial(base+"/agent?agentId=agent-1&hostId=host-1", http.Header{"Authorization": []string{"Agent credential"}})
	if err != nil {
		t.Fatal(err)
	}
	waitAgentOnline(t, tunnel, "agent-1")
	defer agentWS.Close()
	openSeen := make(chan protocol.TunnelFrame, 1)
	go func() {
		var open protocol.TunnelFrame
		if agentWS.ReadJSON(&open) == nil {
			_ = agentWS.WriteJSON(protocol.TunnelFrame{Type: "opened", SessionID: open.SessionID, Purpose: string(agentsession.VNC)})
			openSeen <- open
		}
	}()
	login, _, err := authService.Login(context.Background(), "operator", "password")
	if err != nil {
		t.Fatal(err)
	}
	headers := http.Header{"Cookie": []string{(&http.Cookie{Name: browserSessionCookie, Value: login.Token}).String()}}
	browserWS, _, err := websocket.DefaultDialer.Dial(base+"/browser?hostId=host-1&purpose=vnc&desktopSessionId=builtin-vnc", headers)
	if err != nil {
		t.Fatal(err)
	}
	defer browserWS.Close()
	select {
	case open := <-openSeen:
		if !strings.Contains(string(open.Payload), `"target":"127.0.0.1:5901"`) || !strings.Contains(string(open.Payload), `"mode":"local"`) {
			t.Fatalf("open frame payload = %s; the desktop target must travel with the open frame", open.Payload)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Agent did not receive desktop open")
	}
}

func TestFileAuditQueueWaitsForDownloadTerminalFrameAndStaysBounded(t *testing.T) {
	queue := &fileAuditQueue{}
	download := pendingFileAudit{action: "file.agent.download", record: true, awaitDownloadEnd: true}
	if !queue.Enqueue(download) {
		t.Fatal("enqueue download")
	}
	chunk := protocol.TunnelFrame{Type: "data", Payload: MarshalPayload(protocol.FileRequest{Action: "download.chunk", Sequence: 1})}
	if _, consumed := queue.Receive(chunk); consumed {
		t.Fatal("download chunk must not complete the audit record")
	}
	if pending, consumed := queue.Receive(protocol.TunnelFrame{Type: "error", Error: "download read failed"}); !consumed || pending.action != download.action {
		t.Fatalf("download failure completion = %#v consumed=%v", pending, consumed)
	}
	for index := 0; index < maxPendingFileAudits; index++ {
		if !queue.Enqueue(pendingFileAudit{}) {
			t.Fatalf("queue rejected item %d before its limit", index)
		}
	}
	if queue.Enqueue(pendingFileAudit{}) {
		t.Fatal("queue accepted an unbounded pending request")
	}
}

// Exercise the actual browser WS boundary, not only a mocked file executor.
func TestBrowserFileBoundedTextFitsBase64Envelope(t *testing.T) {
	store := auth.NewMemoryStore()
	store.AddUser(auth.User{ID: "operator", Username: "operator", Role: "member", Password: "password", Enabled: true})
	service := auth.NewService(store, time.Hour)
	resolver := hosts.NewAccessResolver(hosts.NewMemoryRepository(hosts.Host{ID: "host-1", ConnectionMode: "agent", Enabled: true}), map[string][]string{"operator": {"host-1"}})
	agents := browserAgents{}
	sessions := agentsession.New(resolver, agents)
	tunnel := New(agents, sessions)
	mux := http.NewServeMux()
	mux.Handle("/agent", tunnel)
	mux.Handle("/browser", &BrowserHandler{Auth: service, Sessions: sessions, Tunnel: tunnel})
	server := httptest.NewServer(mux)
	defer server.Close()
	base := "ws" + strings.TrimPrefix(server.URL, "http")
	agentWS, _, err := websocket.DefaultDialer.Dial(base+"/agent?agentId=agent-1&hostId=host-1", http.Header{"Authorization": {"Agent credential"}})
	if err != nil {
		t.Fatal(err)
	}
	waitAgentOnline(t, tunnel, "agent-1")
	defer agentWS.Close()
	received := make(chan int, 1)
	go func() {
		var open protocol.TunnelFrame
		if agentWS.ReadJSON(&open) != nil {
			return
		}
		_ = agentWS.WriteJSON(protocol.TunnelFrame{Type: "opened", SessionID: open.SessionID})
		var frame protocol.TunnelFrame
		if agentWS.ReadJSON(&frame) != nil {
			return
		}
		var request protocol.FileRequest
		if json.Unmarshal(frame.Payload, &request) != nil {
			return
		}
		var bytes []byte
		if json.Unmarshal(request.Data, &bytes) != nil {
			return
		}
		received <- len(bytes)
		_ = agentWS.WriteJSON(protocol.TunnelFrame{Type: "data", SessionID: open.SessionID, Payload: MarshalPayload(map[string]any{"success": true})})
	}()
	login, _, err := service.Login(context.Background(), "operator", "password")
	if err != nil {
		t.Fatal(err)
	}
	browserWS, _, err := websocket.DefaultDialer.Dial(base+"/browser?hostId=host-1&purpose=file", http.Header{"Cookie": {(&http.Cookie{Name: browserSessionCookie, Value: login.Token}).String()}})
	if err != nil {
		t.Fatal(err)
	}
	defer browserWS.Close()
	_ = browserWS.SetReadDeadline(time.Now().Add(5 * time.Second))
	var frame protocol.TunnelFrame
	if err = browserWS.ReadJSON(&frame); err != nil || frame.Type != "opened" {
		t.Fatalf("open: %v", err)
	}
	data, _ := json.Marshal([]byte(strings.Repeat("a", 256*1024)))
	if err = browserWS.WriteJSON(map[string]any{"type": "file", "request": protocol.FileRequest{Action: "write", Path: "/safe/large.txt", Data: data}}); err != nil {
		t.Fatal(err)
	}
	if err = browserWS.ReadJSON(&frame); err != nil || frame.Type != "data" {
		t.Fatalf("bounded write: %v %s", err, frame.Type)
	}
	select {
	case count := <-received:
		if count != 256*1024 {
			t.Fatal(count)
		}
	case <-time.After(time.Second):
		t.Fatal("Agent did not receive complete write")
	}
	// Oversized frames are still rejected; raising the valid-file limit does not unbound the channel.
	// The server drops the connection at the read limit; on Windows that can
	// reset the socket while the frame is still being written.
	if err = browserWS.WriteJSON(map[string]any{"type": "file", "request": map[string]any{"action": "write", "path": "/safe/large.txt", "data": strings.Repeat("a", 400*1024)}}); err != nil {
		return
	}
	if err = browserWS.ReadJSON(&frame); err == nil {
		t.Fatal("oversized frame was accepted")
	}
}

func TestFileAuditNamesWhatChangedButNotWhatWasBrowsed(t *testing.T) {
	cases := map[string]protocol.FileRequest{
		"":                      {Action: "list", Path: "/safe"},
		"/etc/app.conf":         {Action: "delete", Path: "/etc/app.conf"},
		"/a -> /b":              {Action: "move", Path: "/a", Target: "/b"},
		"/one (+2) -> /out.tgz": {Action: "archive.create", Paths: []string{"/one", "/two", "/three"}, Target: "/out.tgz"},
	}
	for want, request := range cases {
		if got := fileAuditTarget(request); got != want {
			t.Errorf("%s: target = %q, want %q", request.Action, got, want)
		}
	}
}

// waitAgentOnline waits until the tunnel has registered the Agent's socket:
// the dial returns once the handshake is done, slightly before the server
// side adds the peer, and a browser opened in between is refused.
func waitAgentOnline(t *testing.T, tunnel *Manager, agentID string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !tunnel.Online(agentID) {
		if time.Now().After(deadline) {
			t.Fatalf("agent %s did not come online", agentID)
		}
		time.Sleep(5 * time.Millisecond)
	}
}
