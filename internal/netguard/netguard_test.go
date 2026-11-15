package netguard

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"
)

func TestAllowed(t *testing.T) {
	for _, item := range []struct {
		ip          string
		lan, public bool
	}{
		{"169.254.169.254", false, false},
		{"100.100.100.200", false, false},
		{"fd00:ec2::254", false, false},
		{"fe80::1", false, false},
		{"0.0.0.0", false, false},
		{"224.0.0.1", false, false},
		{"127.0.0.1", true, false},
		{"::1", true, false},
		{"10.1.2.3", true, false},
		{"192.168.1.1", true, false},
		{"100.64.0.1", true, false},
		{"fd12::1", true, false},
		{"8.8.8.8", true, true},
		{"2606:4700::1111", true, true},
	} {
		ip := net.ParseIP(item.ip)
		if Allowed(ip, true) != item.lan || Allowed(ip, false) != item.public {
			t.Errorf("%s: internal allowed %v, public only %v", item.ip, Allowed(ip, true), Allowed(ip, false))
		}
	}
	if Allowed(nil, true) {
		t.Error("an unparsed address must be refused")
	}
}

func TestDialerRefusesAtConnectTime(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := Dialer(time.Second, false).DialContext(ctx, "tcp", listener.Addr().String()); !errors.Is(err, ErrBlocked) {
		t.Fatalf("loopback with public only: %v", err)
	}
	conn, err := Dialer(time.Second, true).DialContext(ctx, "tcp", listener.Addr().String())
	if err != nil {
		t.Fatalf("loopback allowed: %v", err)
	}
	conn.Close()
	if _, err := Dialer(time.Second, true).DialContext(ctx, "tcp", "169.254.169.254:80"); !errors.Is(err, ErrBlocked) {
		t.Fatalf("metadata: %v", err)
	}
}
