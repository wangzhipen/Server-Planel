package k8s

import (
	"context"
	"encoding/pem"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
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

// A forward connects as the panel host, so the target comes from Pods and
// Services that select them, never from hand-written Endpoints.
func TestForwardTargetOnlyPods(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/namespaces/d/services/bare":
			fmt.Fprint(w, `{"spec":{"clusterIP":"10.43.0.9"}}`)
		case "/api/v1/namespaces/d/services/web":
			fmt.Fprint(w, `{"spec":{"clusterIP":"10.43.0.8","selector":{"app":"web"}}}`)
		case "/api/v1/namespaces/d/services/headless":
			fmt.Fprint(w, `{"spec":{"clusterIP":"None","selector":{"app":"db"}}}`)
		case "/api/v1/namespaces/d/endpoints/headless":
			fmt.Fprint(w, `{"subsets":[{"addresses":[{"ip":"10.0.0.1"},{"ip":"10.0.0.2","targetRef":{"kind":"Pod","name":"db-0"}}]}]}`)
		case "/api/v1/namespaces/d/pods/db-0":
			fmt.Fprint(w, `{"status":{"podIP":"10.42.0.7"}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client, err := NewClient(Endpoint{Server: server.URL, CA: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})})
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"web": "10.43.0.8", "headless": "10.42.0.7", "bare": ""} {
		got, err := resolveForwardTargetIP(context.Background(), client, nil, "d", "Service", name)
		if got != want || (err == nil) != (want != "") {
			t.Errorf("%s: %q %v", name, got, err)
		}
	}
}
