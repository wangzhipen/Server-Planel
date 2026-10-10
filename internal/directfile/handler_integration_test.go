package directfile

import (
	"context"
	cryptorand "crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/credentials"
	"github.com/dapenginfo/server-panel-v4/internal/fileaccess"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/remote"
	"github.com/gorilla/websocket"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

func TestDirectSFTPWebSocketRoundTripUsesAuthorizedRoot(t *testing.T) {
	fileRoot := filepath.ToSlash(t.TempDir())
	sftpRoot := fileRoot
	if runtime.GOOS == "windows" {
		// SFTP uses slash-prefixed volume paths, for example /C:/temp.
		sftpRoot = "/" + sftpRoot
	}
	address, hostKey, closeSFTP := startTestSFTP(t, fileRoot)
	defer closeSFTP()

	store := auth.NewMemoryStore()
	store.AddUser(auth.User{ID: "operator", Username: "operator", Role: "member", Password: "password", Enabled: true})
	authService := auth.NewService(store, time.Hour)
	hostAccess := hosts.NewAccessResolver(hosts.NewMemoryRepository(hosts.Host{ID: "direct", Name: "Direct", Address: strings.Split(address, ":")[0], SSHPort: portOf(t, address), ConnectionMode: "direct", CredentialID: "direct-credential", Enabled: true}), map[string][]string{"operator": {"direct"}})
	encodedKey := base64.StdEncoding.EncodeToString(make([]byte, 32))
	credentialResolver, err := credentials.NewResolver(credentials.NewMemoryRepository(), encodedKey)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := credentialResolver.Store("direct-credential", "test-user", "test-password", ""); err != nil {
		t.Fatal(err)
	}
	login, _, err := authService.Login(context.Background(), "operator", "password")
	if err != nil {
		t.Fatal(err)
	}
	if err := authService.SetSelectedHost(context.Background(), login.Token, "direct"); err != nil {
		t.Fatal(err)
	}
	handler := &Handler{Auth: authService, Direct: remote.NewDirectResolver(hostAccess, credentialResolver), SSH: remote.NewSSHClient(remote.SSHClientOptions{}), HostKey: hostKey, Roots: map[string][]string{"direct": {sftpRoot}}}
	mux := http.NewServeMux()
	mux.Handle("/ws/v8/files", handler)
	server := httptest.NewServer(mux)
	defer server.Close()
	headers := http.Header{"Cookie": []string{(&http.Cookie{Name: sessionCookie, Value: login.Token}).String()}}
	ws, response, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http")+"/ws/v8/files?hostId=direct", headers)
	if err != nil {
		if response != nil {
			t.Fatalf("websocket handshake = %v (%s)", err, response.Status)
		}
		t.Fatal(err)
	}
	defer ws.Close()
	if frame := readFrame(t, ws); frame.Type != "opened" {
		t.Fatalf("open frame = %#v", frame)
	}

	writeFileRequest(t, ws, protocol.FileRequest{Action: "drives"})
	var drives []string
	readPayload(t, readFrame(t, ws), &drives)
	if len(drives) != 1 || path.Clean(drives[0]) != path.Clean(sftpRoot) {
		t.Fatalf("configured roots = %#v, expected root=%q", drives, sftpRoot)
	}
	root := drives[0]

	// A target created by another writer after begin must survive finalize.
	raceTarget := root + "/upload-race.txt"
	writeFileRequest(t, ws, protocol.FileRequest{Action: "upload.begin", Path: raceTarget, Size: 5})
	readSuccess(t, readFrame(t, ws), "upload.begin")
	writeFileRequest(t, ws, protocol.FileRequest{Action: "upload.chunk", Offset: 0, Sequence: 0, Data: json.RawMessage(`"aGVsbG8="`)})
	readSuccess(t, readFrame(t, ws), "upload.chunk")
	raceLocal := filepath.Join(filepath.FromSlash(fileRoot), "upload-race.txt")
	if err := os.WriteFile(raceLocal, []byte("other writer"), 0600); err != nil {
		t.Fatal(err)
	}
	writeFileRequest(t, ws, protocol.FileRequest{Action: "upload.finalize"})
	if frame := readFrame(t, ws); frame.Type != "error" {
		t.Fatalf("collision accepted: %+v", frame)
	}
	if bytes, err := os.ReadFile(raceLocal); err != nil || string(bytes) != "other writer" {
		t.Fatal("upload replaced other writer")
	}
	writeFileRequest(t, ws, protocol.FileRequest{Action: "mkdir", Path: root + "/nested"})
	readSuccess(t, readFrame(t, ws), "")

	target := root + "/nested/hello.txt"
	writeFileRequest(t, ws, protocol.FileRequest{Action: "upload.begin", Path: target, Size: 5})
	readSuccess(t, readFrame(t, ws), "upload.begin")
	encoded := json.RawMessage(`"aGVsbG8="`)
	writeFileRequest(t, ws, protocol.FileRequest{Action: "upload.chunk", Offset: 0, Sequence: 0, Data: encoded})
	readSuccess(t, readFrame(t, ws), "upload.chunk")
	writeFileRequest(t, ws, protocol.FileRequest{Action: "upload.finalize"})
	var finalized struct {
		Success  bool   `json:"success"`
		Action   string `json:"action"`
		Checksum string `json:"checksum"`
	}
	readPayload(t, readFrame(t, ws), &finalized)
	if !finalized.Success || finalized.Action != "upload.finalize" || finalized.Checksum == "" {
		t.Fatalf("finalize = %#v", finalized)
	}
	content, err := os.ReadFile(filepath.Join(filepath.FromSlash(fileRoot), "nested", "hello.txt"))
	if err != nil || string(content) != "hello" {
		t.Fatalf("SFTP target = %q, %v", content, err)
	}

	writeFileRequest(t, ws, protocol.FileRequest{Action: "download", Path: target, Length: 5})
	var downloaded, expectedSequence int
	for {
		frame := readFrame(t, ws)
		var payload struct {
			Action   string `json:"action"`
			Data     []byte `json:"data"`
			Sequence int    `json:"sequence"`
		}
		readPayload(t, frame, &payload)
		if payload.Action == "download.chunk" {
			if payload.Sequence != expectedSequence {
				t.Fatalf("download sequence=%d want=%d", payload.Sequence, expectedSequence)
			}
			expectedSequence++
			downloaded += len(payload.Data)
			continue
		}
		if payload.Action != "download.finalize" || downloaded != 5 {
			t.Fatalf("download completion=%#v bytes=%d", payload, downloaded)
		}
		break
	}
	// The protocol rejects an explicitly oversized transfer before reading any
	// bytes, instead of returning a successful but truncated download.
	writeFileRequest(t, ws, protocol.FileRequest{Action: "download", Path: target, Length: maxTransferBytes + 1})
	if frame := readFrame(t, ws); frame.Type != "error" || frame.Error != "download exceeds maximum size" {
		t.Fatalf("oversized download rejection = %#v", frame)
	}
	writeFileRequest(t, ws, protocol.FileRequest{Action: "upload.begin", Path: root + "/too-large.bin", Size: maxTransferBytes + 1})
	if frame := readFrame(t, ws); frame.Type != "error" || frame.Error != "upload exceeds maximum size" {
		t.Fatalf("oversized upload rejection = %#v", frame)
	}

	// A stale editor baseline is rejected at the real SFTP execution end.
	writeFileRequest(t, ws, protocol.FileRequest{Action: "write", Path: target, ExpectedRevision: fileaccess.Revision([]byte("obsolete")), Data: json.RawMessage(`"dW53YW50ZWQ="`)})
	if frame := readFrame(t, ws); frame.Type != "error" || !strings.Contains(frame.Error, "FILE_CONFLICT") {
		t.Fatalf("stale editor result=%+v", frame)
	}
	original, err := os.ReadFile(filepath.Join(filepath.FromSlash(fileRoot), "nested", "hello.txt"))
	if err != nil || string(original) != "hello" {
		t.Fatal("stale editor changed target")
	}
	writeFileRequest(t, ws, protocol.FileRequest{Action: "chmod", Path: target, Mode: "4755"})
	if frame := readFrame(t, ws); frame.Type != "error" {
		t.Fatal("special permission mode accepted")
	}
	writeFileRequest(t, ws, protocol.FileRequest{Action: "chmod", Path: root + "/../../outside", Mode: "640"})
	if frame := readFrame(t, ws); frame.Type != "error" {
		t.Fatal("out-of-root chmod accepted")
	}

	// Exercise the browser-facing mutation aliases against the same SFTP
	// session. Direct SFTP uses delete for both files and empty directories;
	// accepting rmdir keeps the Agent and Direct file contracts compatible.
	moved := root + "/moved-中文.txt"
	writeFileRequest(t, ws, protocol.FileRequest{Action: "rename", Path: target, Target: moved})
	var renamed struct {
		Path string `json:"path"`
	}
	readPayload(t, readFrame(t, ws), &renamed)
	if path.Clean(renamed.Path) != path.Clean(moved) {
		t.Fatalf("rename path = %q, want %q", renamed.Path, moved)
	}
	if _, err := os.Stat(filepath.Join(filepath.FromSlash(fileRoot), "moved-中文.txt")); err != nil {
		t.Fatalf("renamed SFTP target missing: %v", err)
	}
	writeFileRequest(t, ws, protocol.FileRequest{Action: "delete", Path: moved})
	readSuccess(t, readFrame(t, ws), "")
	writeFileRequest(t, ws, protocol.FileRequest{Action: "rmdir", Path: root + "/nested"})
	readSuccess(t, readFrame(t, ws), "")
	if _, err := os.Stat(filepath.Join(filepath.FromSlash(fileRoot), "nested")); !os.IsNotExist(err) {
		t.Fatalf("deleted SFTP directory still exists: %v", err)
	}

	writeFileRequest(t, ws, protocol.FileRequest{Action: "list", Path: root + "/../../outside"})
	if frame := readFrame(t, ws); frame.Type != "error" || frame.Error != "file path is denied" {
		t.Fatalf("escape rejection = %#v", frame)
	}
}

type wsFrame struct {
	Type    string          `json:"type"`
	Error   string          `json:"error"`
	Payload json.RawMessage `json:"payload"`
}

func readFrame(t *testing.T, ws *websocket.Conn) wsFrame {
	t.Helper()
	_ = ws.SetReadDeadline(time.Now().Add(5 * time.Second))
	var frame wsFrame
	if err := ws.ReadJSON(&frame); err != nil {
		t.Fatal(err)
	}
	return frame
}

func writeFileRequest(t *testing.T, ws *websocket.Conn, request protocol.FileRequest) {
	t.Helper()
	if err := ws.WriteJSON(map[string]any{"type": "file", "request": request}); err != nil {
		t.Fatal(err)
	}
}

func readPayload(t *testing.T, frame wsFrame, target any) {
	t.Helper()
	if frame.Type != "data" || json.Unmarshal(frame.Payload, target) != nil {
		t.Fatalf("data frame = %#v", frame)
	}
}

func readSuccess(t *testing.T, frame wsFrame, action string) {
	t.Helper()
	var payload struct {
		Success bool   `json:"success"`
		Action  string `json:"action"`
	}
	readPayload(t, frame, &payload)
	if !payload.Success || (action != "" && payload.Action != action) {
		t.Fatalf("%s response = %#v", action, payload)
	}
}

func portOf(t *testing.T, address string) int {
	t.Helper()
	_, raw, err := net.SplitHostPort(address)
	if err != nil {
		t.Fatal(err)
	}
	var port int
	if _, err := fmt.Sscanf(raw, "%d", &port); err != nil {
		t.Fatal(err)
	}
	return port
}

func startTestSFTP(t *testing.T, workDir string) (string, ssh.HostKeyCallback, func()) {
	t.Helper()
	private, err := rsa.GenerateKey(cryptorand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(private)
	if err != nil {
		t.Fatal(err)
	}
	config := &ssh.ServerConfig{PasswordCallback: func(metadata ssh.ConnMetadata, password []byte) (*ssh.Permissions, error) {
		if metadata.User() == "test-user" && string(password) == "test-password" {
			return nil, nil
		}
		return nil, errors.New("invalid test SSH password")
	}}
	config.AddHostKey(signer)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var connections sync.WaitGroup
	done := make(chan struct{})
	connections.Add(1)
	go func() {
		defer connections.Done()
		for {
			connection, acceptErr := listener.Accept()
			if acceptErr != nil {
				return
			}
			connections.Add(1)
			go func() {
				defer connections.Done()
				serveTestSFTP(connection, config, workDir)
			}()
		}
	}()
	return listener.Addr().String(), remote.NewFingerprintHostKeyCallback(map[string]string{listener.Addr().String(): ssh.FingerprintSHA256(signer.PublicKey())}), func() {
		close(done)
		_ = listener.Close()
		connections.Wait()
	}
}

func serveTestSFTP(connection net.Conn, config *ssh.ServerConfig, workDir string) {
	sshConnection, channels, requests, err := ssh.NewServerConn(connection, config)
	if err != nil {
		return
	}
	defer sshConnection.Close()
	go ssh.DiscardRequests(requests)
	for channel := range channels {
		if channel.ChannelType() != "session" {
			_ = channel.Reject(ssh.UnknownChannelType, "session required")
			continue
		}
		stream, requests, err := channel.Accept()
		if err != nil {
			continue
		}
		for request := range requests {
			if request.Type != "subsystem" || len(request.Payload) < 4 || string(request.Payload[4:]) != "sftp" {
				_ = request.Reply(false, nil)
				continue
			}
			_ = request.Reply(true, nil)
			server, err := sftp.NewServer(stream, sftp.WithServerWorkingDirectory(workDir))
			if err == nil {
				_ = server.Serve()
				_ = server.Close()
			}
			break
		}
	}
}
