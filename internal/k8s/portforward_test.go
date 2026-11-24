package k8s

import (
	"context"
	"io"
	"net"
	"testing"
	"time"
)

func TestRunPortForwardLoopProxiesTCPTraffic(t *testing.T) {
	// Echo backend simulating a cluster Service/Pod.
	backend, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer backend.Close()
	go func() {
		for {
			c, err := backend.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				_, _ = io.Copy(conn, conn)
			}(c)
		}
	}()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	live := &livePortForward{
		meta:     PortForwardSession{ID: "pf-test", ClusterID: "c1", ListenAddr: listener.Addr().String()},
		ownerID:  "u1",
		listener: listener,
		cancel:   cancel,
	}
	go runPortForwardLoop(ctx, live, func(dctx context.Context) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(dctx, "tcp", backend.Addr().String())
	})
	defer cancel()

	conn, err := net.DialTimeout("tcp", listener.Addr().String(), 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
	if _, err := conn.Write([]byte("ping-k8s")); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 8)
	if _, err := io.ReadFull(conn, buf); err != nil {
		t.Fatal(err)
	}
	if string(buf) != "ping-k8s" {
		t.Fatalf("got %q, want ping-k8s", string(buf))
	}
}
