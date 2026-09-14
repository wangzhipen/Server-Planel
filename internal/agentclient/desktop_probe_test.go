package agentclient

import (
	"fmt"
	"net"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/remote"
)

func TestRFBHandshakeRequired(t *testing.T) {
	for _, tc := range []struct {
		name   string
		greet  string
		wantOK bool
	}{
		{name: "valid", greet: "RFB 003.008\n", wantOK: true},
		{name: "tcp-only", greet: "HTTP/1.1 200 OK\n", wantOK: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()
			go func() {
				conn, acceptErr := listener.Accept()
				if acceptErr != nil {
					return
				}
				defer conn.Close()
				_, _ = conn.Write([]byte(tc.greet))
			}()
			_, portText, _ := net.SplitHostPort(listener.Addr().String())
			var port int
			_, _ = fmt.Sscanf(portText, "%d", &port)
			gotPort, gotOK, _ := probeVNC([]int{port})
			if gotOK != tc.wantOK || (gotOK && gotPort != port) {
				t.Fatalf("probe=(%d,%v), want port=%d ok=%v", gotPort, gotOK, port, tc.wantOK)
			}
		})
	}
}

func TestVNCNoGreetingTimeout(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	accepted := make(chan struct{})
	go func() {
		conn, acceptErr := listener.Accept()
		if acceptErr != nil {
			return
		}
		close(accepted)
		defer conn.Close()
		// Deliberately keep the TCP socket open without sending RFB greeting.
		time.Sleep(2 * time.Second)
	}()
	_, portText, _ := net.SplitHostPort(listener.Addr().String())
	var port int
	_, _ = fmt.Sscanf(portText, "%d", &port)
	started := time.Now()
	_, ok, reason := probeVNC([]int{port})
	if ok || reason != "VNC_GREETING_TIMEOUT" {
		t.Fatalf("probe=(%v,%q), want timeout", ok, reason)
	}
	if elapsed := time.Since(started); elapsed > 2*time.Second {
		t.Fatalf("greeting timeout took %s", elapsed)
	}
	select {
	case <-accepted:
	case <-time.After(time.Second):
		t.Fatal("probe did not reach fixture")
	}
}

func TestNoPublicVNCListener(t *testing.T) {
	for _, target := range []string{"0.0.0.0:5900", "192.168.64.125:5900", "[fe80::1]:5900", "127.0.0.1:22"} {
		if err := (remote.VNCProvider{}).ValidateTarget(target); err == nil {
			t.Fatalf("unsafe VNC target accepted: %s", target)
		}
	}
	// A valid local listener is only advertised after an RFB greeting.
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		conn, acceptErr := listener.Accept()
		if acceptErr == nil {
			defer conn.Close()
			_, _ = conn.Write([]byte("RFB 003.008\n"))
		}
	}()
	_, portText, _ := net.SplitHostPort(listener.Addr().String())
	var port int
	_, _ = fmt.Sscanf(portText, "%d", &port)
	if _, ok, _ := probeVNC([]int{port}); !ok {
		t.Fatalf("loopback RFB listener was not detected")
	}
}
