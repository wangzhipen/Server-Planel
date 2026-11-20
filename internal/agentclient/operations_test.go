package agentclient

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/fileaccess"
)

func TestOperationsFileLifecycleUsesBoundedProtocolAndCanonicalPaths(t *testing.T) {
	root := t.TempDir()
	op := NewOperations(fileaccess.Policy{AllowedRoots: []string{root}})
	frames := make(chan protocol.TunnelFrame, 16)
	send := func(frame protocol.TunnelFrame) error { frames <- frame; return nil }
	ctx := context.Background()
	op.Handle(ctx, protocol.TunnelFrame{Type: "open", SessionID: "file-1", Purpose: "file"}, send)
	op.Handle(ctx, protocol.TunnelFrame{Type: "data", SessionID: "file-1", Payload: payload(protocol.FileRequest{Action: "mkdir", Path: "nested"})}, send)
	op.Handle(ctx, protocol.TunnelFrame{Type: "data", SessionID: "file-1", Payload: payload(protocol.FileRequest{Action: "list", Path: root})}, send)
	var listed protocol.TunnelFrame
	for len(frames) > 0 {
		listed = <-frames
	}
	var entries []protocol.FileEntry
	if err := json.Unmarshal(listed.Payload, &entries); err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Path != filepath.Join(root, "nested") {
		t.Fatalf("entries=%#v", entries)
	}

	data := []byte("hello 世界")
	sum := sha256.Sum256(data)
	op.Handle(ctx, protocol.TunnelFrame{Type: "data", SessionID: "file-1", Payload: payload(protocol.FileRequest{Action: "upload.begin", Path: "copy.txt", Size: int64(len(data))})}, send)
	op.Handle(ctx, protocol.TunnelFrame{Type: "data", SessionID: "file-1", Payload: payload(protocol.FileRequest{Action: "upload.chunk", Offset: 0, Data: mustJSON(data)})}, send)
	op.Handle(ctx, protocol.TunnelFrame{Type: "data", SessionID: "file-1", Payload: payload(protocol.FileRequest{Action: "upload.finalize", Checksum: hex.EncodeToString(sum[:])})}, send)
	got, err := os.ReadFile(filepath.Join(root, "copy.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(data) {
		t.Fatalf("got %q", got)
	}
	frames = make(chan protocol.TunnelFrame, 8)
	op.Handle(ctx, protocol.TunnelFrame{Type: "data", SessionID: "file-1", Payload: payload(protocol.FileRequest{Action: "read", Path: "copy.txt", Length: 256})}, send)
	readFrame := <-frames
	var readResult struct {
		Content string `json:"content"`
	}
	if err := json.Unmarshal(readFrame.Payload, &readResult); err != nil || readResult.Content != string(data) {
		t.Fatalf("read result=%s err=%v", readFrame.Payload, err)
	}
	op.Handle(ctx, protocol.TunnelFrame{Type: "data", SessionID: "file-1", Payload: payload(protocol.FileRequest{Action: "write", Path: "edited.txt", Data: mustJSON([]byte("edited"))})}, send)
	<-frames // write acknowledgement
	if _, err := os.Stat(filepath.Join(root, "edited.txt")); err != nil {
		t.Fatalf("write did not create file: %v", err)
	}
	op.Handle(ctx, protocol.TunnelFrame{Type: "data", SessionID: "file-1", Payload: payload(protocol.FileRequest{Action: "copy", Path: "copy.txt", Target: "copy-duplicate.txt"})}, send)
	copyFrame := <-frames // copy acknowledgement
	var copyResult map[string]any
	if err := json.Unmarshal(copyFrame.Payload, &copyResult); err != nil || copyResult["success"] != true {
		t.Fatalf("copy frame=%s err=%v", copyFrame.Payload, err)
	}
	if copied, err := os.ReadFile(filepath.Join(root, "copy-duplicate.txt")); err != nil || string(copied) != string(data) {
		t.Fatalf("copy result=%q err=%v", copied, err)
	}
	op.Handle(ctx, protocol.TunnelFrame{Type: "data", SessionID: "file-1", Payload: payload(protocol.FileRequest{Action: "search", Path: root, Target: "copy"})}, send)
	searchFrame := <-frames
	var matches []protocol.FileEntry
	if err := json.Unmarshal(searchFrame.Payload, &matches); err != nil || len(matches) != 2 {
		t.Fatalf("search result=%s err=%v", searchFrame.Payload, err)
	}
}

func TestFixedWindowsOperationReloadMapsToRestartService(t *testing.T) {
	command, args, err := fixedWindowsOperation("services", "reload", protocol.OperationRequest{Area: "services", Action: "reload", Name: "Spooler", Confirm: true})
	if err != nil {
		t.Fatal(err)
	}
	joined := command + " " + strings.Join(args, " ")
	if !strings.Contains(joined, "Restart-Service -Name 'Spooler' -Force") {
		t.Fatalf("windows reload command = %q", joined)
	}
}

func TestOperationsFileUploadRejectsOutOfOrderAndOversizedChunks(t *testing.T) {
	root := t.TempDir()
	op := NewOperations(fileaccess.Policy{AllowedRoots: []string{root}})
	frames := make(chan protocol.TunnelFrame, 8)
	send := func(frame protocol.TunnelFrame) error { frames <- frame; return nil }
	ctx := context.Background()
	defer op.Handle(ctx, protocol.TunnelFrame{Type: "close", SessionID: "file-1"}, send)
	op.Handle(ctx, protocol.TunnelFrame{Type: "open", SessionID: "file-1", Purpose: "file"}, send)
	op.Handle(ctx, protocol.TunnelFrame{Type: "data", SessionID: "file-1", Payload: payload(protocol.FileRequest{Action: "upload.begin", Path: "copy.txt", Size: 4})}, send)
	op.Handle(ctx, protocol.TunnelFrame{Type: "data", SessionID: "file-1", Payload: payload(protocol.FileRequest{Action: "upload.chunk", Offset: 1, Sequence: 0, Data: mustJSON([]byte("test"))})}, send)
	<-frames // opened
	<-frames // upload.begin acknowledgement
	response := <-frames
	var result map[string]string
	if err := json.Unmarshal(response.Payload, &result); err != nil || result["error"] != "upload offset is invalid" {
		t.Fatalf("out of order result=%s err=%v", response.Payload, err)
	}
	op.Handle(ctx, protocol.TunnelFrame{Type: "data", SessionID: "file-1", Payload: payload(protocol.FileRequest{Action: "upload.chunk", Offset: 0, Sequence: 0, Data: mustJSON(make([]byte, maxUploadChunk+1))})}, send)
	response = <-frames
	if err := json.Unmarshal(response.Payload, &result); err != nil || result["error"] != "upload chunk exceeds protocol limit" {
		t.Fatalf("oversized result=%s err=%v", response.Payload, err)
	}
}

func TestOperationsFileUploadCancelRemovesPartialFile(t *testing.T) {
	root := t.TempDir()
	op := NewOperations(fileaccess.Policy{AllowedRoots: []string{root}})
	frames := make(chan protocol.TunnelFrame, 8)
	send := func(frame protocol.TunnelFrame) error { frames <- frame; return nil }
	ctx := context.Background()
	op.Handle(ctx, protocol.TunnelFrame{Type: "open", SessionID: "file-1", Purpose: "file"}, send)
	op.Handle(ctx, protocol.TunnelFrame{Type: "data", SessionID: "file-1", Payload: payload(protocol.FileRequest{Action: "upload.begin", Path: "partial.txt", Size: 10})}, send)
	<-frames
	begin := <-frames
	var beginResult map[string]any
	if err := json.Unmarshal(begin.Payload, &beginResult); err != nil || beginResult["success"] != true {
		t.Fatalf("begin result=%s err=%v", begin.Payload, err)
	}
	op.Handle(ctx, protocol.TunnelFrame{Type: "data", SessionID: "file-1", Payload: payload(protocol.FileRequest{Action: "upload.chunk", Offset: 0, Sequence: 0, Data: mustJSON([]byte("partial"))})}, send)
	<-frames
	op.Handle(ctx, protocol.TunnelFrame{Type: "data", SessionID: "file-1", Payload: payload(protocol.FileRequest{Action: "upload.cancel"})}, send)
	cancel := <-frames
	var cancelResult map[string]any
	if err := json.Unmarshal(cancel.Payload, &cancelResult); err != nil || cancelResult["success"] != true {
		t.Fatalf("cancel result=%s err=%v", cancel.Payload, err)
	}
	if _, err := os.Stat(filepath.Join(root, "partial.txt")); !os.IsNotExist(err) {
		t.Fatalf("partial upload still exists, err=%v", err)
	}
}

func payload(value any) json.RawMessage { raw, _ := json.Marshal(value); return raw }

func TestOperationsIgnoreServerControlFrames(t *testing.T) {
	op := NewOperations(fileaccess.Policy{})
	for _, frameType := range []string{"error", "closed", "opened", "pong"} {
		called := false
		op.Handle(context.Background(), protocol.TunnelFrame{Type: frameType, SessionID: "closed-session"}, func(protocol.TunnelFrame) error {
			called = true
			return nil
		})
		if called {
			t.Fatalf("server control frame %q generated a response", frameType)
		}
	}
}

func TestDesktopOperationRejectsForgedTargetsBeforeDial(t *testing.T) {
	op := NewOperations(fileaccess.Policy{})
	frames := make(chan protocol.TunnelFrame, 2)
	send := func(frame protocol.TunnelFrame) error { frames <- frame; return nil }
	op.Handle(context.Background(), protocol.TunnelFrame{Type: "open", SessionID: "desktop-1", Purpose: "rdp", Payload: payload(struct {
		Target string `json:"target"`
	}{Target: "10.0.0.5:3389"})}, send)
	response := <-frames
	if response.Type != "error" || !strings.Contains(response.Error, "not allowed") {
		t.Fatalf("forged desktop target response=%#v", response)
	}
	op.Handle(context.Background(), protocol.TunnelFrame{Type: "open", SessionID: "desktop-2", Purpose: "rdp", Payload: payload(struct {
		Target string `json:"target"`
	}{Target: "127.0.0.1:5900"})}, send)
	response = <-frames
	if response.Type != "error" || !strings.Contains(response.Error, "port") {
		t.Fatalf("cross-protocol desktop target response=%#v", response)
	}
}

func TestDesktopCloseClosesProviderSocket(t *testing.T) {
	op := NewOperations(fileaccess.Policy{})
	provider, peer := net.Pipe()
	defer peer.Close()
	op.desktopDial = func(context.Context, string) (net.Conn, error) { return provider, nil }
	frames := make(chan protocol.TunnelFrame, 4)
	send := func(frame protocol.TunnelFrame) error { frames <- frame; return nil }
	op.Handle(context.Background(), protocol.TunnelFrame{Type: "open", SessionID: "desktop-close", Purpose: "vnc", Payload: payload(struct {
		Target string `json:"target"`
	}{Target: "127.0.0.1:5900"})}, send)
	opened := <-frames
	if opened.Type != "opened" {
		t.Fatalf("desktop open=%#v", opened)
	}
	op.Handle(context.Background(), protocol.TunnelFrame{Type: "close", SessionID: "desktop-close", Purpose: "vnc"}, send)
	_ = peer.SetReadDeadline(time.Now().Add(time.Second))
	var probe [1]byte
	if _, err := peer.Read(probe[:]); err == nil {
		t.Fatal("provider socket remained open after desktop close")
	}
	op.mu.Lock()
	_, retained := op.desktops["desktop-close"]
	op.mu.Unlock()
	if retained {
		t.Fatal("desktop session retained after provider close")
	}
}

func TestDesktopParentCancellationClosesProviderSocket(t *testing.T) {
	op := NewOperations(fileaccess.Policy{})
	provider, peer := net.Pipe()
	defer peer.Close()
	op.desktopDial = func(context.Context, string) (net.Conn, error) { return provider, nil }
	frames := make(chan protocol.TunnelFrame, 4)
	send := func(frame protocol.TunnelFrame) error { frames <- frame; return nil }
	ctx, cancel := context.WithCancel(context.Background())
	op.Handle(ctx, protocol.TunnelFrame{Type: "open", SessionID: "desktop-context", Purpose: "vnc", Payload: payload(struct {
		Target string `json:"target"`
	}{Target: "127.0.0.1:5900"})}, send)
	if opened := <-frames; opened.Type != "opened" {
		t.Fatalf("desktop open=%#v", opened)
	}
	cancel()
	_ = peer.SetReadDeadline(time.Now().Add(time.Second))
	var probe [1]byte
	if _, err := peer.Read(probe[:]); err == nil {
		t.Fatal("provider socket remained open after parent cancellation")
	}
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		op.mu.Lock()
		_, retained := op.desktops["desktop-context"]
		op.mu.Unlock()
		if !retained {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("desktop session retained after parent cancellation")
}

func TestVNCFramebufferTimeout(t *testing.T) {
	op := NewOperations(fileaccess.Policy{})
	provider, peer := net.Pipe()
	defer peer.Close()
	op.desktopDial = func(context.Context, string) (net.Conn, error) { return provider, nil }
	frames := make(chan protocol.TunnelFrame, 4)
	send := func(frame protocol.TunnelFrame) error { frames <- frame; return nil }
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	op.Handle(ctx, protocol.TunnelFrame{Type: "open", SessionID: "desktop-framebuffer-timeout", Purpose: "vnc", Payload: payload(struct {
		Target string `json:"target"`
	}{Target: "127.0.0.1:5900"})}, send)
	if opened := <-frames; opened.Type != "opened" {
		t.Fatalf("desktop open=%#v", opened)
	}
	_ = peer.SetReadDeadline(time.Now().Add(time.Second))
	var probe [1]byte
	if _, err := peer.Read(probe[:]); err == nil {
		t.Fatal("provider socket remained open after framebuffer timeout")
	}
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		op.mu.Lock()
		_, retained := op.desktops["desktop-framebuffer-timeout"]
		op.mu.Unlock()
		if !retained {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("framebuffer timeout retained desktop session")
}

func TestDesktopLeaseWaitDoesNotBlockTunnelClose(t *testing.T) {
	op := NewOperations(fileaccess.Policy{})
	peers := make([]net.Conn, 0, 2)
	op.desktopDial = func(context.Context, string) (net.Conn, error) {
		provider, peer := net.Pipe()
		peers = append(peers, peer)
		return provider, nil
	}
	defer func() {
		for _, peer := range peers {
			_ = peer.Close()
		}
	}()
	frames := make(chan protocol.TunnelFrame, 8)
	send := func(frame protocol.TunnelFrame) error { frames <- frame; return nil }
	open := func(id string) {
		op.Handle(context.Background(), protocol.TunnelFrame{Type: "open", SessionID: id, Purpose: "vnc", Payload: payload(struct {
			Target string `json:"target"`
		}{Target: "127.0.0.1:5900"})}, send)
	}
	open("desktop-lease-a")
	select {
	case frame := <-frames:
		if frame.Type != "opened" {
			t.Fatalf("first desktop open=%#v", frame)
		}
	case <-time.After(time.Second):
		t.Fatal("first desktop open did not complete")
	}
	started := time.Now()
	open("desktop-lease-b")
	if elapsed := time.Since(started); elapsed > 100*time.Millisecond {
		t.Fatalf("second desktop open blocked tunnel handler for %s", elapsed)
	}
	op.Handle(context.Background(), protocol.TunnelFrame{Type: "close", SessionID: "desktop-lease-a", Purpose: "vnc"}, send)
	deadline := time.After(time.Second)
	for {
		select {
		case frame := <-frames:
			if frame.Type == "opened" && frame.SessionID == "desktop-lease-b" {
				op.Handle(context.Background(), protocol.TunnelFrame{Type: "close", SessionID: "desktop-lease-b", Purpose: "vnc"}, send)
				return
			}
		case <-deadline:
			t.Fatal("second desktop open did not proceed after first close")
		}
	}
}

func TestDesktopOldGenerationCloseDoesNotKillNewSession(t *testing.T) {
	op := NewOperations(fileaccess.Policy{})
	peers := make([]net.Conn, 0, 2)
	var peersMu sync.Mutex
	op.desktopDial = func(context.Context, string) (net.Conn, error) {
		provider, peer := net.Pipe()
		peersMu.Lock()
		peers = append(peers, peer)
		peersMu.Unlock()
		return provider, nil
	}
	defer func() {
		peersMu.Lock()
		deferredPeers := append([]net.Conn(nil), peers...)
		peersMu.Unlock()
		for _, peer := range deferredPeers {
			_ = peer.Close()
		}
	}()
	frames := make(chan protocol.TunnelFrame, 8)
	send := func(frame protocol.TunnelFrame) error { frames <- frame; return nil }
	open := func(generation uint64) {
		op.Handle(context.Background(), protocol.TunnelFrame{Type: "open", SessionID: "desktop-generation", Generation: generation, Purpose: "vnc", Payload: payload(struct {
			Target string `json:"target"`
		}{Target: "127.0.0.1:5900"})}, send)
		deadline := time.After(time.Second)
		for {
			select {
			case frame := <-frames:
				// Closing the previous generation is asynchronous and may be
				// queued before the replacement's opened acknowledgement.
				if frame.Type == "opened" && frame.Generation == generation {
					return
				}
			case <-deadline:
				t.Fatalf("desktop open generation=%d did not complete", generation)
			}
		}
	}
	open(1)
	open(2)
	op.Handle(context.Background(), protocol.TunnelFrame{Type: "close", SessionID: "desktop-generation", Generation: 1, Purpose: "vnc"}, send)
	op.mu.Lock()
	current := op.desktops["desktop-generation"]
	op.mu.Unlock()
	if current == nil || current.generation != 2 {
		t.Fatalf("stale close removed replacement desktop session: %#v", current)
	}
	op.Handle(context.Background(), protocol.TunnelFrame{Type: "close", SessionID: "desktop-generation", Generation: 2, Purpose: "vnc"}, send)
	op.mu.Lock()
	_, retained := op.desktops["desktop-generation"]
	op.mu.Unlock()
	if retained {
		t.Fatal("current generation did not close")
	}
}

func TestOperationsInventoryTunnelCollectsWithoutShell(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux inventory collector is platform-specific")
	}
	op := NewOperations(fileaccess.Policy{})
	frames := make(chan protocol.TunnelFrame, 4)
	send := func(frame protocol.TunnelFrame) error { frames <- frame; return nil }
	op.Handle(context.Background(), protocol.TunnelFrame{Type: "open", SessionID: "inventory-1", Purpose: "inventory"}, send)
	opened := <-frames
	if opened.Type != "opened" || opened.Purpose != "inventory" {
		t.Fatalf("opened frame=%#v", opened)
	}
	op.Handle(context.Background(), protocol.TunnelFrame{Type: "data", SessionID: "inventory-1", Purpose: "inventory", Payload: payload(protocol.InventoryCommand{Action: "collect"})}, send)
	response := <-frames
	var result protocol.InventoryResponse
	if err := json.Unmarshal(response.Payload, &result); err != nil || !result.Success || len(result.Inventory) == 0 {
		t.Fatalf("inventory response=%#v err=%v", result, err)
	}
}

func TestOperationsDockerTunnelRejectsUnknownActionWithoutShell(t *testing.T) {
	op := NewOperations(fileaccess.Policy{})
	frames := make(chan protocol.TunnelFrame, 4)
	send := func(frame protocol.TunnelFrame) error { frames <- frame; return nil }
	op.Handle(context.Background(), protocol.TunnelFrame{Type: "open", SessionID: "docker-1", Purpose: "docker"}, send)
	opened := <-frames
	if opened.Type != "opened" || opened.Purpose != "docker" {
		t.Fatalf("opened frame=%#v", opened)
	}
	op.Handle(context.Background(), protocol.TunnelFrame{Type: "data", SessionID: "docker-1", Purpose: "docker", Payload: payload(protocol.DockerRequest{Action: "arbitrary-shell"})}, send)
	response := <-frames
	var result protocol.DockerResponse
	if err := json.Unmarshal(response.Payload, &result); err != nil || result.Error == "" {
		t.Fatalf("Docker invalid response=%#v err=%v", result, err)
	}
}

func TestOperationsDockerCloseCancelsInFlightSession(t *testing.T) {
	op := NewOperations(fileaccess.Policy{})
	ctx, cancel := context.WithCancel(context.Background())
	op.dockerSessions["docker-cancel"] = &dockerSession{ctx: ctx, cancel: cancel}
	op.close("docker-cancel")
	select {
	case <-ctx.Done():
	default:
		t.Fatal("closing Docker session did not cancel its context")
	}
}

func TestFixedOperationCommandRejectsArbitraryNamesAndRequiresConfirmation(t *testing.T) {
	if _, _, err := fixedOperationCommand(protocol.OperationRequest{Area: "services", Action: "status", Name: "sshd;rm -rf /"}); err == nil {
		t.Fatal("unsafe service name must be rejected")
	}
	if _, _, err := fixedOperationCommand(protocol.OperationRequest{Area: "processes", Action: "terminate", PID: 1}); err == nil {
		t.Fatal("process termination must require confirmation")
	}
	if command, args, err := fixedOperationCommand(protocol.OperationRequest{Area: "ports", Action: "list"}); err != nil || command == "" || len(args) == 0 {
		t.Fatalf("fixed port command = %q %#v, %v", command, args, err)
	}
}

func TestLinuxOperationUsesBoundedRootHelper(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux Agent service uses the privileged helper")
	}
	command, args, err := operationCommand(protocol.OperationRequest{Area: "services", Action: "logs", Name: "sshd"})
	if err != nil || command != "sudo" || !strings.Contains(strings.Join(args, " "), "operation-helper services logs sshd 0 false") {
		t.Fatalf("operation helper command = %q %#v err=%v", command, args, err)
	}
	if _, err := ValidateOperationHelperArgs([]string{"services", "restart", "sshd", "0", "false"}); err == nil {
		t.Fatal("unconfirmed privileged operation was accepted")
	}
	request, err := ValidateOperationHelperArgs([]string{"services", "logs", "sshd", "0", "false"})
	if err != nil || request.Name != "sshd" {
		t.Fatalf("valid helper args rejected: %#v err=%v", request, err)
	}
}

func TestLinuxOperationUsesConfiguredAcceptanceHelper(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux Agent service uses the privileged helper")
	}
	t.Setenv("SERVER_PANEL_AGENT_HELPER_BINARY", "/opt/server-panel-acceptance/candidate/server-panel-agent")
	command, args, err := operationCommand(protocol.OperationRequest{Area: "services", Action: "logs", Name: "sshd"})
	if err != nil || command != "sudo" || len(args) < 2 || args[1] != "/opt/server-panel-acceptance/candidate/server-panel-agent" {
		t.Fatalf("configured operation helper command = %q %#v err=%v", command, args, err)
	}
	t.Setenv("SERVER_PANEL_AGENT_HELPER_BINARY", "relative/server-panel-agent")
	_, fallbackArgs, err := operationCommand(protocol.OperationRequest{Area: "services", Action: "logs", Name: "sshd"})
	if err != nil || len(fallbackArgs) < 2 || fallbackArgs[1] != softwareHelperBinary {
		t.Fatalf("invalid configured helper did not fall back safely: %#v err=%v", fallbackArgs, err)
	}
}

func TestOperationHelperSudoersIsBounded(t *testing.T) {
	content := OperationHelperSudoers()
	if !strings.Contains(content, "/usr/local/bin/server-panel-agent operation-helper *") || strings.Contains(content, "sh -c") {
		t.Fatalf("unexpected operation sudoers=%q", content)
	}
}

func TestLinuxCronOperationCarriesOnlyValidatedFieldsToHelper(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("cron helper is Linux-specific")
	}
	request := protocol.OperationRequest{Area: "cron", Action: "create", Name: "nightly", Schedule: "0 2 * * *", Command: "echo ok", Scope: "user", Confirm: true}
	command, args, err := operationCommand(request)
	if err != nil || command != "sudo" || len(args) != 12 {
		t.Fatalf("cron helper command=%q args=%#v err=%v", command, args, err)
	}
	decoded, err := ValidateOperationHelperArgs(args[3:])
	if err != nil || decoded.Command != "echo ok" || decoded.Schedule != "0 2 * * *" {
		t.Fatalf("decoded cron request=%#v err=%v", decoded, err)
	}
	if _, _, err := fixedOperationCommand(protocol.OperationRequest{Area: "cron", Action: "create", Name: "nightly", Schedule: "0 2 * * *", Command: "echo ok", Scope: "user", Confirm: false}); err == nil {
		t.Fatal("unconfirmed cron mutation accepted")
	}
}

func TestWebsitePortSurvivesBoundedLinuxOperationHelper(t *testing.T) {
	args := []string{"website", "create", "", "0", "true", "", "", "", "", "acceptance.example.test", "/var/www/acceptance", "", "43127"}
	request, err := ValidateOperationHelperArgs(args)
	if err != nil || request.Port != 43127 {
		t.Fatalf("website helper request=%#v err=%v", request, err)
	}
	command, commandArgs, err := OperationHelperCommand(args)
	if err != nil || command != "/bin/sh" || !strings.Contains(strings.Join(commandArgs, " "), "listen 43127;") {
		t.Fatalf("website helper command=%q args=%#v err=%v", command, commandArgs, err)
	}
}
func TestAgentReadOnlyOperationPrivilegeAllowlist(t *testing.T) {
	allowed := []protocol.OperationRequest{
		{Area: "overview", Action: "get"},
		{Area: "services", Action: "list"},
		{Area: "services", Action: "status", Name: "sshd"},
		{Area: "processes", Action: "list"},
		{Area: "network", Action: "status"},
		{Area: "network", Action: "interfaces"},
		{Area: "network", Action: "routes"},
		{Area: "network", Action: "dns"},
	}
	for _, request := range allowed {
		if !unprivilegedReadOperation(request) {
			t.Errorf("read-only operation was not allowlisted: %#v", request)
		}
	}
	denied := []protocol.OperationRequest{
		{Area: "services", Action: "restart", Name: "sshd", Confirm: true},
		{Area: "processes", Action: "terminate", PID: 123, Confirm: true},
		{Area: "cron", Action: "create", Name: "nightly", Schedule: "0 2 * * *", Command: "echo ok", Scope: "user", Confirm: true},
		{Area: "security", Action: "scan"},
		// Socket owners are visible only to root, so listings use the broker.
		{Area: "ports", Action: "list"},
		{Area: "ports", Action: "connections"},
		{Area: "network", Action: "ports"},
		{Area: "network", Action: "connections"},
	}
	for _, request := range denied {
		if unprivilegedReadOperation(request) {
			t.Errorf("operation escaped the unprivileged read-only allowlist: %#v", request)
		}
	}
}

func TestLinuxReadOnlyHostOperationsDoNotRequireSudo(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux Agent command selection is platform-specific")
	}
	for _, request := range []protocol.OperationRequest{
		{Area: "overview", Action: "get"},
		{Area: "services", Action: "list"},
		{Area: "services", Action: "status", Name: "sshd"},
		{Area: "processes", Action: "list"},
		{Area: "network", Action: "status"},
		{Area: "network", Action: "interfaces"},
		{Area: "network", Action: "routes"},
		{Area: "network", Action: "dns"},
	} {
		command, args, err := operationCommand(request)
		if err != nil || command != "/bin/sh" || len(args) != 2 || args[0] != "-c" || strings.Contains(strings.Join(args, " "), "sudo") {
			t.Errorf("read-only command elevated or malformed for %#v: command=%q args=%#v err=%v", request, command, args, err)
		}
	}
	for _, request := range []protocol.OperationRequest{
		{Area: "services", Action: "restart", Name: "sshd", Confirm: true},
		{Area: "processes", Action: "terminate", PID: 123, Confirm: true},
		{Area: "cron", Action: "create", Name: "nightly", Schedule: "0 2 * * *", Command: "echo ok", Scope: "user", Confirm: true},
		{Area: "security", Action: "scan"},
		// Socket owners are visible only to root.
		{Area: "ports", Action: "list"},
		{Area: "network", Action: "connections"},
	} {
		command, args, err := operationCommand(request)
		if err != nil || command != "sudo" || !strings.Contains(strings.Join(args, " "), "operation-helper") {
			t.Errorf("privileged operation bypassed the bounded helper for %#v: command=%q args=%#v err=%v", request, command, args, err)
		}
	}
	mutation := protocol.OperationRequest{Area: "services", Action: "restart", Name: "sshd", Confirm: true}
	command, args, err := operationCommand(mutation)
	if err != nil || command != "sudo" || !strings.Contains(strings.Join(args, " "), "operation-helper services restart sshd 0 true") {
		t.Fatalf("service mutation did not remain behind the bounded helper: command=%q args=%#v err=%v", command, args, err)
	}
}

func TestOperationsDirSizeCountsTheFolderTree(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "site", "logs"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, size := range map[string]int{"site/index.html": 100, "site/logs/a.log": 250} {
		if err := os.WriteFile(filepath.Join(root, name), make([]byte, size), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	op := NewOperations(fileaccess.Policy{AllowedRoots: []string{root}})
	frames := make(chan protocol.TunnelFrame, 4)
	send := func(frame protocol.TunnelFrame) error { frames <- frame; return nil }
	ctx := context.Background()
	op.Handle(ctx, protocol.TunnelFrame{Type: "open", SessionID: "file-size", Purpose: "file"}, send)
	op.Handle(ctx, protocol.TunnelFrame{Type: "data", SessionID: "file-size", Payload: payload(protocol.FileRequest{Action: "dirsize", Path: filepath.Join(root, "site")})}, send)
	var last protocol.TunnelFrame
	for len(frames) > 0 {
		last = <-frames
	}
	var result struct {
		Success bool  `json:"success"`
		Size    int64 `json:"size"`
		Files   int64 `json:"files"`
		Partial bool  `json:"partial"`
	}
	if err := json.Unmarshal(last.Payload, &result); err != nil || !result.Success || result.Size != 350 || result.Files != 2 || result.Partial {
		t.Fatalf("frame=%+v result=%+v err=%v", last, result, err)
	}
}

// A symbolic link is marked as one with its target, and a link to a
// directory opens like a directory (/bin -> usr/bin was listed as a 7-byte
// "other" file that offered edit and download).
func TestOperationsFileListMarksSymlinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges on Windows")
	}
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "usr", "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "file.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("usr/bin", filepath.Join(root, "bin")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("missing", filepath.Join(root, "dangling")); err != nil {
		t.Fatal(err)
	}
	op := NewOperations(fileaccess.Policy{AllowedRoots: []string{root}})
	frames := make(chan protocol.TunnelFrame, 8)
	send := func(frame protocol.TunnelFrame) error { frames <- frame; return nil }
	ctx := context.Background()
	op.Handle(ctx, protocol.TunnelFrame{Type: "open", SessionID: "file-l", Purpose: "file"}, send)
	op.Handle(ctx, protocol.TunnelFrame{Type: "data", SessionID: "file-l", Payload: payload(protocol.FileRequest{Action: "list", Path: root})}, send)
	var listed protocol.TunnelFrame
	for len(frames) > 0 {
		listed = <-frames
	}
	var entries []protocol.FileEntry
	if err := json.Unmarshal(listed.Payload, &entries); err != nil {
		t.Fatal(err)
	}
	byName := map[string]protocol.FileEntry{}
	for _, entry := range entries {
		byName[entry.Name] = entry
	}
	if link := byName["bin"]; !link.Symlink || !link.Directory || link.Target != "usr/bin" {
		t.Fatalf("directory link %+v", link)
	}
	if link := byName["dangling"]; !link.Symlink || link.Directory || link.Target != "missing" {
		t.Fatalf("dangling link %+v", link)
	}
	if file := byName["file.txt"]; file.Symlink || file.Directory {
		t.Fatalf("plain file %+v", file)
	}
}
