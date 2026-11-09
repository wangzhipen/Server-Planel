package portmap

import (
	"bufio"
	"context"
	"errors"
	"net"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

// greetServer stands in for the target service: it greets, then echoes.
func greetServer(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				conn.Write([]byte("SSH-2.0-Fake\r\n"))
				line, _ := bufio.NewReader(conn).ReadString('\n')
				conn.Write([]byte("echo:" + line))
			}()
		}
	}()
	return ln.Addr().String()
}

func newService(t *testing.T, upstream string, dialed *[]string) *Service {
	resolver := hosts.NewAccessResolver(hosts.NewMemoryRepository(hosts.Host{ID: "host-1", Name: "web01", ConnectionMode: "agent", Enabled: true}), map[string][]string{})
	port := freePort(t)
	return &Service{
		ResolveUser: func(_ context.Context, id string) (hosts.User, error) { return hosts.User{ID: id, Role: "admin"}, nil },
		Path:        filepath.Join(t.TempDir(), "port-mappings.json"), Hosts: resolver, MinPort: port, MaxPort: port + 20, BindHost: "127.0.0.1",
		Dial: func(ctx context.Context, user hosts.User, host hosts.Host, target string, lan bool) (net.Conn, error) {
			*dialed = append(*dialed, target+"|"+strconv.FormatBool(lan)+"|"+user.ID)
			return net.Dial("tcp", upstream)
		},
	}
}

func TestForwardingAllowlistTestAndPersistence(t *testing.T) {
	upstream := greetServer(t)
	var dialed []string
	service := newService(t, upstream, &dialed)
	if err := service.Start(); err != nil {
		t.Fatal(err)
	}
	admin := hosts.User{ID: "admin-1", Role: "admin"}
	if _, err := service.Create(admin, Input{HostID: "host-1", TargetHost: "8.8.8.8", TargetPort: 22, AllowFrom: []string{"127.0.0.1"}}); !errors.Is(err, ErrTargetDenied) {
		t.Fatalf("public target err=%v", err)
	}
	if _, err := service.Create(admin, Input{HostID: "host-1", TargetHost: "127.0.0.1", TargetPort: 22}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("missing allowlist err=%v", err)
	}
	status, err := service.Create(admin, Input{HostID: "host-1", Name: "ssh", TargetHost: "localhost", TargetPort: 22, AllowFrom: []string{"127.0.0.1/32"}})
	if err != nil || !status.Listening {
		t.Fatalf("create status=%+v err=%v", status, err)
	}
	conn, err := net.Dial("tcp", "127.0.0.1:"+strconv.Itoa(status.ListenPort))
	if err != nil {
		t.Fatal(err)
	}
	reader := bufio.NewReader(conn)
	greeting, _ := reader.ReadString('\n')
	conn.Write([]byte("ping\n"))
	reply, _ := reader.ReadString('\n')
	conn.Close()
	if greeting != "SSH-2.0-Fake\r\n" || reply != "echo:ping\n" {
		t.Fatalf("relay greeting=%q reply=%q", greeting, reply)
	}
	if len(dialed) != 1 || dialed[0] != "127.0.0.1:22|false|admin-1" {
		t.Fatalf("dialed %v", dialed)
	}
	result, err := service.Test(context.Background(), admin, status.ID)
	if err != nil || !result.OK || result.Banner != "SSH-2.0-Fake" || result.Transport != "agent" {
		t.Fatalf("test result=%+v err=%v", result, err)
	}
	lan, err := service.Create(admin, Input{HostID: "host-1", TargetHost: "192.168.1.20", TargetPort: 3389, AllowFrom: []string{"10.0.0.0/8"}, Enabled: new(bool)})
	if err != nil || lan.Listening {
		t.Fatalf("disabled lan rule=%+v err=%v", lan, err)
	}
	lan, _ = service.SetEnabled(admin, lan.ID, true)
	rejected, err := net.Dial("tcp", "127.0.0.1:"+strconv.Itoa(lan.ListenPort))
	if err == nil {
		rejected.SetReadDeadline(time.Now().Add(time.Second))
		if n, _ := rejected.Read(make([]byte, 1)); n != 0 {
			t.Fatal("client outside the allowlist received data")
		}
		rejected.Close()
	}
	time.Sleep(50 * time.Millisecond)
	for _, item := range service.List(admin) {
		if item.ID == lan.ID && item.Rejected != 1 {
			t.Fatalf("rejected count %+v", item)
		}
	}

	reloaded := &Service{ResolveUser: service.ResolveUser, Path: service.Path, Hosts: service.Hosts, Dial: service.Dial, MinPort: service.MinPort, MaxPort: service.MaxPort, BindHost: "127.0.0.1"}
	service.mu.Lock()
	for _, item := range service.rules {
		service.stop(item)
	}
	service.mu.Unlock()
	if err := reloaded.Start(); err != nil {
		t.Fatal(err)
	}
	items := reloaded.List(admin)
	if len(items) != 2 || !items[0].Listening || !items[1].Listening || items[1].TargetHost != "192.168.1.20" {
		t.Fatalf("reloaded %+v", items)
	}
	if err := reloaded.Delete(admin, items[0].ID); err != nil || len(reloaded.List(admin)) != 1 {
		t.Fatalf("delete err=%v", err)
	}
	if _, err := reloaded.Test(context.Background(), hosts.User{ID: "viewer", Role: "member"}, items[1].ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unauthorized test err=%v", err)
	}
}

func TestStoppedListenerComesBackOnItsOwn(t *testing.T) {
	upstream := greetServer(t)
	var dialed []string
	service := newService(t, upstream, &dialed)
	service.retryInterval = time.Hour // relisten is driven by hand below
	if err := service.Start(); err != nil {
		t.Fatal(err)
	}
	admin := hosts.User{ID: "admin-1", Role: "admin"}
	status, err := service.Create(admin, Input{HostID: "host-1", Name: "ssh", TargetHost: "localhost", TargetPort: 22, AllowFrom: []string{"127.0.0.1/32"}})
	if err != nil || !status.Listening {
		t.Fatalf("create status=%+v err=%v", status, err)
	}
	service.mu.Lock()
	item := service.rules[status.ID]
	service.mu.Unlock()
	item.mu.Lock()
	broken := item.listener
	item.mu.Unlock()
	broken.Close() // fails under serve, as a dead socket would
	address := "127.0.0.1:" + strconv.Itoa(status.ListenPort)
	deadline := time.Now().Add(2 * time.Second)
	for {
		item.mu.Lock()
		down := item.listener == nil
		item.mu.Unlock()
		if down {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("listener not marked down")
		}
		time.Sleep(10 * time.Millisecond)
	}
	squatter, err := net.Listen("tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	service.relisten()
	if got := service.List(admin)[0]; got.Listening || got.ListenError == "" || got.Recovered != 0 {
		t.Fatalf("port still taken: %+v", got)
	}
	squatter.Close()
	service.relisten()
	got := service.List(admin)[0]
	if !got.Listening || got.Recovered != 1 || got.RecoveredAt == nil || got.ListenError != "" {
		t.Fatalf("after the port freed: %+v", got)
	}
	conn, err := net.Dial("tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	greeting, _ := bufio.NewReader(conn).ReadString('\n')
	conn.Close()
	if greeting != "SSH-2.0-Fake\r\n" {
		t.Fatalf("relay after recovery greeting=%q", greeting)
	}
	if _, err := service.SetEnabled(admin, status.ID, false); err != nil {
		t.Fatal(err)
	}
	service.relisten()
	if got := service.List(admin)[0]; got.Listening {
		t.Fatal("a disabled mapping came back")
	}
}

func TestRevokedMappingStaysDown(t *testing.T) {
	upstream := greetServer(t)
	var dialed []string
	service := newService(t, upstream, &dialed)
	service.retryInterval = time.Hour
	if err := service.Start(); err != nil {
		t.Fatal(err)
	}
	admin := hosts.User{ID: "admin-1", Role: "admin"}
	status, err := service.Create(admin, Input{HostID: "host-1", TargetHost: "localhost", TargetPort: 22, AllowFrom: []string{"127.0.0.1/32"}})
	if err != nil {
		t.Fatal(err)
	}
	service.mu.Lock()
	item := service.rules[status.ID]
	service.mu.Unlock()
	service.revokeMapping(item)
	service.relisten()
	if got := service.List(admin)[0]; got.Listening || got.Recovered != 0 {
		t.Fatalf("revoked mapping came back: %+v", got)
	}
}
