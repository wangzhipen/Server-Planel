package portmap

import (
	"bufio"
	"context"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"io"
	"net"
	"strconv"
	"testing"
	"time"
)

func TestOneWayActivityKeepsMappingAliveUntilIdle(t *testing.T) {
	var dialed []string
	s := newService(t, "", &dialed)
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	s.idleTimeout = 80 * time.Millisecond
	s.Dial = func(context.Context, hosts.User, hosts.Host, string, bool) (net.Conn, error) {
		a, b := net.Pipe()
		go func() { defer b.Close(); _, _ = io.Copy(io.Discard, b) }()
		return a, nil
	}
	actor := hosts.User{ID: "admin", Role: "admin"}
	rule, err := s.Create(actor, Input{HostID: "host-1", TargetHost: "localhost", TargetPort: 22, AllowFrom: []string{"127.0.0.1/32"}})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Delete(actor, rule.ID)
	c, err := net.Dial("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(rule.ListenPort)))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(3 * time.Second))
	for i := 0; i < 16; i++ {
		if _, err := c.Write([]byte("ongoing upload")); err != nil {
			t.Fatalf("active one-way upload closed: %v", err)
		}
		time.Sleep(15 * time.Millisecond)
	}
	start := time.Now()
	var b [1]byte
	if _, err := c.Read(b[:]); err == nil {
		t.Fatal("idle mapping returned unexpected data")
	}
	if time.Since(start) > time.Second {
		t.Fatal("idle flow was not closed within budget")
	}
}

func TestDisableClosesEstablishedTCPFlow(t *testing.T) {
	var dialed []string
	s := newService(t, greetServer(t), &dialed)
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	actor := hosts.User{ID: "admin", Role: "admin"}
	rule, err := s.Create(actor, Input{HostID: "host-1", TargetHost: "localhost", TargetPort: 22, AllowFrom: []string{"127.0.0.1/32"}})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Delete(actor, rule.ID)
	c, err := net.Dial("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(rule.ListenPort)))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(2 * time.Second))
	r := bufio.NewReader(c)
	if _, err = r.ReadString('\n'); err != nil {
		t.Fatal(err)
	}
	status, err := s.SetEnabled(actor, rule.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	if status.Enabled || status.Listening {
		t.Fatal("disabled mapping still listening")
	}
	_, _ = c.Write([]byte("after-disable\n"))
	if reply, err := r.ReadString('\n'); err == nil || reply != "" {
		t.Fatalf("disabled connection received %q (%v)", reply, err)
	}
	if _, err := s.SetEnabled(actor, rule.ID, true); err != nil {
		t.Fatal(err)
	}
	next, err := net.Dial("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(rule.ListenPort)))
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close()
	_ = next.SetDeadline(time.Now().Add(2 * time.Second))
	if _, err := bufio.NewReader(next).ReadString('\n'); err != nil {
		t.Fatal(err)
	}
}
