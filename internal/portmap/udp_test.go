package portmap

import (
	"context"
	"errors"
	"net"
	"strconv"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// udpEcho stands in for a datagram service such as DNS: it echoes with a prefix.
func udpEcho(t *testing.T) string {
	t.Helper()
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pc.Close() })
	go func() {
		buffer := make([]byte, 2048)
		for {
			n, addr, err := pc.ReadFrom(buffer)
			if err != nil {
				return
			}
			pc.WriteTo(append([]byte("echo:"), buffer[:n]...), addr)
		}
	}()
	return pc.LocalAddr().String()
}

func TestUDPForwardingKeepsFlowsPerClient(t *testing.T) {
	upstream := udpEcho(t)
	var dialed []string
	service := newService(t, "", &dialed)
	service.DialUDP = func(ctx context.Context, user hosts.User, host hosts.Host, target string, lan bool) (net.Conn, error) {
		dialed = append(dialed, "udp|"+target)
		return net.Dial("udp", upstream)
	}
	if err := service.Start(); err != nil {
		t.Fatal(err)
	}
	admin := hosts.User{ID: "admin-1", Role: "admin"}
	if _, err := service.Create(admin, Input{HostID: "host-1", TargetHost: "127.0.0.1", TargetPort: 53, Protocol: "sctp", AllowFrom: []string{"127.0.0.1"}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown protocol err=%v", err)
	}
	status, err := service.Create(admin, Input{HostID: "host-1", Name: "dns", TargetHost: "127.0.0.1", TargetPort: 53, Protocol: "UDP", AllowFrom: []string{"127.0.0.1/32"}})
	if err != nil || !status.Listening || status.Protocol != "udp" {
		t.Fatalf("create status=%+v err=%v", status, err)
	}
	listen := "127.0.0.1:" + strconv.Itoa(status.ListenPort)
	for _, word := range []string{"one", "two"} {
		client, err := net.Dial("udp", listen)
		if err != nil {
			t.Fatal(err)
		}
		client.SetDeadline(time.Now().Add(3 * time.Second))
		for i := 0; i < 2; i++ {
			client.Write([]byte(word))
			reply := make([]byte, 64)
			n, err := client.Read(reply)
			if err != nil || string(reply[:n]) != "echo:"+word {
				t.Fatalf("reply=%q err=%v", reply[:n], err)
			}
		}
		client.Close()
	}
	// Two client sockets, two datagrams each: one channel per client.
	if len(dialed) != 2 || dialed[0] != "udp|127.0.0.1:53" {
		t.Fatalf("dialed %v", dialed)
	}
	result, err := service.Test(context.Background(), admin, status.ID)
	if err != nil || !result.OK || result.Transport != "agent/udp" {
		t.Fatalf("test result=%+v err=%v", result, err)
	}

	direct := hosts.NewAccessResolver(hosts.NewMemoryRepository(hosts.Host{ID: "ssh-1", Name: "db", ConnectionMode: "direct_ssh", Enabled: true}), map[string][]string{})
	sshOnly := &Service{Path: service.Path + ".ssh", Hosts: direct, DialUDP: service.DialUDP, MinPort: service.MinPort, MaxPort: service.MaxPort, BindHost: "127.0.0.1"}
	if err := sshOnly.Start(); err != nil {
		t.Fatal(err)
	}
	if _, err := sshOnly.Create(admin, Input{HostID: "ssh-1", TargetHost: "127.0.0.1", TargetPort: 53, Protocol: "udp", AllowFrom: []string{"127.0.0.1"}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("UDP over direct SSH must be refused: %v", err)
	}
	service.mu.Lock()
	for _, item := range service.rules {
		service.stop(item)
	}
	service.mu.Unlock()
}
