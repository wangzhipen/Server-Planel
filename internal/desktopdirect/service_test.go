package desktopdirect

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/credentials"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/remote"
	"golang.org/x/crypto/ssh"
)

// fakeHost is an SSH server that answers the probe with a set reply, runs the
// install by recording what it was given, and forwards loopback ports to
// listeners of the test.
type fakeHost struct {
	t        *testing.T
	address  string
	hostKey  ssh.HostKeyCallback
	probe    string
	install  func(args, stdin string) (string, uint32)
	forwards map[int]string // port on the host's loopback -> test listener

	mu     sync.Mutex
	dialed []string
	closed chan struct{}
}

func startHost(t *testing.T) *fakeHost {
	t.Helper()
	_, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(private)
	if err != nil {
		t.Fatal(err)
	}
	config := &ssh.ServerConfig{PasswordCallback: func(metadata ssh.ConnMetadata, password []byte) (*ssh.Permissions, error) {
		if metadata.User() == "root" && string(password) == "secret" {
			return nil, nil
		}
		return nil, errors.New("wrong password")
	}}
	config.AddHostKey(signer)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	host := &fakeHost{t: t, address: listener.Addr().String(), forwards: map[int]string{}, closed: make(chan struct{}, 16)}
	host.hostKey = remote.NewFingerprintHostKeyCallback(map[string]string{host.address: ssh.FingerprintSHA256(signer.PublicKey())})
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		for {
			connection, err := listener.Accept()
			if err != nil {
				return
			}
			go host.serve(connection, config)
		}
	}()
	return host
}

func (h *fakeHost) serve(connection net.Conn, config *ssh.ServerConfig) {
	server, channels, requests, err := ssh.NewServerConn(connection, config)
	if err != nil {
		return
	}
	defer func() { h.closed <- struct{}{} }()
	defer server.Close()
	go ssh.DiscardRequests(requests)
	for channel := range channels {
		switch channel.ChannelType() {
		case "session":
			go h.session(channel)
		case "direct-tcpip":
			go h.forward(channel)
		default:
			_ = channel.Reject(ssh.UnknownChannelType, "no")
		}
	}
}

func (h *fakeHost) session(newChannel ssh.NewChannel) {
	channel, requests, err := newChannel.Accept()
	if err != nil {
		return
	}
	defer channel.Close()
	for request := range requests {
		if request.Type != "exec" {
			_ = request.Reply(request.Type == "env", nil)
			continue
		}
		command := string(request.Payload[4:])
		_ = request.Reply(true, nil)
		output, status := "", uint32(127)
		switch {
		case command == probeScript:
			output, status = h.probe, 0
		case strings.HasPrefix(command, "f=$(mktemp)") && strings.Contains(command, provisionScript) && h.install != nil:
			line, _ := readLine(channel)
			args := command[strings.LastIndex(command, `sh "$f" `)+len(`sh "$f" `):]
			args = args[:strings.Index(args, ";")]
			output, status = h.install(args, line)
		}
		_, _ = io.WriteString(channel, output)
		_, _ = channel.SendRequest("exit-status", false, binary.BigEndian.AppendUint32(nil, status))
		return
	}
}

func readLine(reader io.Reader) (string, error) {
	var line []byte
	buffer := make([]byte, 1)
	for {
		if _, err := reader.Read(buffer); err != nil {
			return string(line), err
		}
		if buffer[0] == '\n' {
			return string(line), nil
		}
		line = append(line, buffer[0])
	}
}

func (h *fakeHost) forward(newChannel ssh.NewChannel) {
	var target struct {
		Host       string
		Port       uint32
		OriginHost string
		OriginPort uint32
	}
	if err := ssh.Unmarshal(newChannel.ExtraData(), &target); err != nil {
		_ = newChannel.Reject(ssh.ConnectionFailed, "bad request")
		return
	}
	h.mu.Lock()
	h.dialed = append(h.dialed, net.JoinHostPort(target.Host, strconv.Itoa(int(target.Port))))
	local, ok := h.forwards[int(target.Port)]
	h.mu.Unlock()
	if target.Host != "127.0.0.1" || !ok {
		_ = newChannel.Reject(ssh.ConnectionFailed, "connection refused")
		return
	}
	upstream, err := net.Dial("tcp", local)
	if err != nil {
		_ = newChannel.Reject(ssh.ConnectionFailed, err.Error())
		return
	}
	channel, requests, err := newChannel.Accept()
	if err != nil {
		_ = upstream.Close()
		return
	}
	go ssh.DiscardRequests(requests)
	go func() { _, _ = io.Copy(upstream, channel); _ = upstream.Close() }()
	_, _ = io.Copy(channel, upstream)
	_ = channel.Close()
}

// echoServer stands in for the host's VNC server: it greets like RFB and
// echoes the rest.
func echoServer(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		for {
			connection, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer connection.Close()
				_, _ = io.WriteString(connection, "RFB 003.008\n")
				_, _ = io.Copy(connection, connection)
			}()
		}
	}()
	return listener.Addr().String()
}

var operator = hosts.User{ID: "operator", Role: "member"}

func newService(t *testing.T, host *fakeHost) *Service {
	t.Helper()
	address, port, _ := net.SplitHostPort(host.address)
	sshPort, _ := strconv.Atoi(port)
	access := hosts.NewAccessResolver(hosts.NewMemoryRepository(hosts.Host{ID: "box", Name: "Box", Address: address, SSHPort: sshPort, ConnectionMode: "direct", CredentialID: "box-login", Enabled: true}), map[string][]string{"operator": {"box"}})
	resolver, err := credentials.NewResolver(credentials.NewMemoryRepository(), base64.StdEncoding.EncodeToString(make([]byte, 32)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := resolver.Store("box-login", "root", "secret", ""); err != nil {
		t.Fatal(err)
	}
	return &Service{Direct: remote.NewDirectResolver(access, resolver), SSH: remote.NewSSHClient(remote.SSHClientOptions{}), HostKey: host.hostKey}
}

func TestProbeFindsARunningVNCServer(t *testing.T) {
	host := startHost(t)
	host.probe = "listen=5901\nbin=Xvnc\nunit=active\ndesktop=startxfce4\ndesktop=gnome-session\n"
	capability, err := newService(t, host).Probe(context.Background(), operator, "box")
	if err != nil {
		t.Fatal(err)
	}
	vnc := capability.Protocols[remote.ProtocolVNC]
	if !capability.Supported || vnc.Port != 5901 || !vnc.Listener || !vnc.Installed || !vnc.Running {
		t.Fatalf("capability = %+v", capability)
	}
	if len(capability.AvailableProtocols) != 1 || capability.AvailableProtocols[0] != remote.ProtocolVNC {
		t.Fatalf("available protocols = %v", capability.AvailableProtocols)
	}
	if capability.Reason != "desktop=startxfce4,gnome-session" {
		t.Fatalf("reason = %q", capability.Reason)
	}
}

func TestProbeInstalledButNotListening(t *testing.T) {
	host := startHost(t)
	host.probe = "bin=vncserver\nunit=inactive\n"
	capability, err := newService(t, host).Probe(context.Background(), operator, "box")
	if err != nil {
		t.Fatal(err)
	}
	vnc := capability.Protocols[remote.ProtocolVNC]
	if capability.Supported || !vnc.Supported || !vnc.Installed || vnc.Running || vnc.Port != 0 {
		t.Fatalf("capability = %+v", capability)
	}
	if !strings.Contains(vnc.Reason, "no VNC listener") || len(capability.AvailableProtocols) != 0 {
		t.Fatalf("reason = %q, available = %v", vnc.Reason, capability.AvailableProtocols)
	}
}

func TestAccessIsChecked(t *testing.T) {
	host := startHost(t)
	service := newService(t, host)
	if _, err := service.Probe(context.Background(), hosts.User{ID: "stranger", Role: "member"}, "box"); err == nil {
		t.Fatal("a user without access to the host could probe it")
	}
	if _, err := service.Dial(context.Background(), hosts.User{ID: "stranger", Role: "member"}, "box", 5901); err == nil {
		t.Fatal("a user without access to the host could reach its VNC port")
	}
	if _, err := (&Service{}).Probe(context.Background(), operator, "box"); !errors.Is(err, remote.ErrUnavailable) {
		t.Fatalf("an unconfigured service = %v, want ErrUnavailable", err)
	}
	var missing *Service
	if _, err := missing.connect(context.Background(), operator, "box"); !errors.Is(err, remote.ErrUnavailable) {
		t.Fatalf("a nil service = %v, want ErrUnavailable", err)
	}
}

func TestDialTunnelsToTheLoopbackVNCPort(t *testing.T) {
	host := startHost(t)
	host.forwards[5901] = echoServer(t)
	service := newService(t, host)
	for _, port := range []int{22, 5432, 0} {
		if _, err := service.Dial(context.Background(), operator, "box", port); !errors.Is(err, remote.ErrInvalidTarget) {
			t.Fatalf("Dial port %d = %v, want ErrInvalidTarget", port, err)
		}
	}
	conn, err := service.Dial(context.Background(), operator, "box", 5901)
	if err != nil {
		t.Fatal(err)
	}
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	greeting := make([]byte, 12)
	if _, err := io.ReadFull(conn, greeting); err != nil || string(greeting) != "RFB 003.008\n" {
		t.Fatalf("greeting %q, %v", greeting, err)
	}
	if _, err := io.WriteString(conn, "ping"); err != nil {
		t.Fatal(err)
	}
	echo := make([]byte, 4)
	if _, err := io.ReadFull(conn, echo); err != nil || string(echo) != "ping" {
		t.Fatalf("echo %q, %v", echo, err)
	}
	host.mu.Lock()
	dialed := append([]string(nil), host.dialed...)
	host.mu.Unlock()
	if len(dialed) != 1 || dialed[0] != "127.0.0.1:5901" {
		t.Fatalf("the tunnel went to %v, want only the host's loopback 127.0.0.1:5901", dialed)
	}
	// Closing the stream closes its SSH connection too, once.
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	_ = conn.Close()
	select {
	case <-host.closed:
	case <-time.After(10 * time.Second):
		t.Fatal("the SSH connection stayed open after the stream was closed")
	}
	// A port nothing listens on fails, and leaves no connection open.
	if _, err := service.Dial(context.Background(), operator, "box", 5900); err == nil {
		t.Fatal("Dial to a closed port succeeded")
	}
	select {
	case <-host.closed:
	case <-time.After(10 * time.Second):
		t.Fatal("a failed Dial left its SSH connection open")
	}
}

func TestDialAddressForwardsAsAsked(t *testing.T) {
	host := startHost(t)
	host.forwards[8080] = echoServer(t)
	conn, err := newService(t, host).DialAddress(context.Background(), operator, "box", "127.0.0.1:8080")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	greeting := make([]byte, 12)
	if _, err := io.ReadFull(conn, greeting); err != nil {
		t.Fatal(err)
	}
}

func waitProvision(t *testing.T, service *Service, want string) string {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if state, message := service.ProvisionStatus("box"); state == want {
			return message
		}
		time.Sleep(10 * time.Millisecond)
	}
	state, message := service.ProvisionStatus("box")
	t.Fatalf("provision state %q (%s), want %q", state, message, want)
	return ""
}

func TestProvisionInstallsInTheBackground(t *testing.T) {
	host := startHost(t)
	release := make(chan struct{})
	var gotArgs, gotPassword string
	host.install = func(args, stdin string) (string, uint32) {
		gotArgs, gotPassword = args, stdin
		<-release
		return "VNC ready on 127.0.0.1:5901\n", 0
	}
	service := newService(t, host)
	if state, _ := service.ProvisionStatus("box"); state != "" {
		t.Fatalf("state before any install = %q", state)
	}
	if err := service.Provision(context.Background(), operator, "box", remote.DirectProvisionRequest{Password: "abc\n123", Desktop: "xfce"}); !errors.Is(err, remote.ErrProvisionPassword) {
		t.Fatalf("a password with a line break = %v", err)
	}
	if err := service.Provision(context.Background(), operator, "box", remote.DirectProvisionRequest{Password: "s3cret!", Desktop: "xfce"}); err != nil {
		t.Fatal(err)
	}
	if message := waitProvision(t, service, "running"); !strings.Contains(message, "Xfce") {
		t.Fatalf("running message %q does not name the desktop", message)
	}
	if err := service.Provision(context.Background(), operator, "box", remote.DirectProvisionRequest{Password: "s3cret!"}); err == nil {
		t.Fatal("a second install started while one is running")
	}
	close(release)
	if message := waitProvision(t, service, "succeeded"); !strings.Contains(message, "VNC ready") {
		t.Fatalf("succeeded message %q", message)
	}
	if gotArgs != "xfce" || gotPassword != "s3cret!" {
		t.Fatalf("the install got desktop %q and password %q", gotArgs, gotPassword)
	}
}

func TestProvisionReportsAFailure(t *testing.T) {
	host := startHost(t)
	var gotArgs string
	host.install = func(args, _ string) (string, uint32) {
		gotArgs = args
		return strings.Repeat("x", 500) + "unsupported package manager\n", 1
	}
	service := newService(t, host)
	if err := service.Provision(context.Background(), operator, "box", remote.DirectProvisionRequest{Password: "s3cret!", Desktop: "gnome"}); err != nil {
		t.Fatal(err)
	}
	message := waitProvision(t, service, "failed")
	if !strings.HasSuffix(message, "unsupported package manager") || !strings.Contains(message, "…") {
		t.Fatalf("failed message %q", message)
	}
	if gotArgs != "light" {
		t.Fatalf("an unknown desktop became %q, want light", gotArgs)
	}
	// A failed install can be started again.
	if err := service.Provision(context.Background(), operator, "box", remote.DirectProvisionRequest{Password: "s3cret!"}); err != nil {
		t.Fatalf("starting again after a failure: %v", err)
	}
	waitProvision(t, service, "failed")
}

func TestTail(t *testing.T) {
	if got := tail("  short \n", 10); got != "short" {
		t.Fatalf("tail = %q", got)
	}
	if got := tail("0123456789abc", 3); got != "…abc" {
		t.Fatalf("tail = %q", got)
	}
}
