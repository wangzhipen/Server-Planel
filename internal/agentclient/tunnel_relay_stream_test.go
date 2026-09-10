package agentclient

import (
	"context"
	"encoding/pem"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/relay"
	"github.com/dapenginfo/server-panel-v4/internal/remote"
)

func TestRelayHTTPS2AgentStreamKeepsHandshakeAlive(t *testing.T) {
	broker, err := relay.NewBroker(relay.Limits{IdleTimeout: time.Minute, MaxLifetime: time.Hour}, remote.DefaultTargetPolicy(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = broker.RegisterAgent("agent-stream", "host-stream", "machine-stream", "agent-secret", "relay-primary"); err != nil {
		t.Fatal(err)
	}
	server, err := relay.NewServer(relay.ServerConfig{Broker: broker, PanelCredential: "panel-secret"})
	if err != nil {
		t.Fatal(err)
	}
	httpServer := httptest.NewUnstartedServer(server)
	httpServer.EnableHTTP2 = true
	httpServer.StartTLS()
	defer httpServer.Close()
	trusted := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: httpServer.Certificate().Raw})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	connected := make(chan struct{})
	errCh := make(chan error, 1)
	go func() {
		errCh <- runTunnelHTTPStream(ctx, Config{
			PanelURL: httpServer.URL, AgentID: "agent-stream", HostID: "host-stream",
			Credential: "agent-secret", AgentVersion: "v8", TrustedCAPEM: string(trusted),
		}, httpServer.URL+"/relay/v8/agent/stream?agentId=agent-stream&hostId=host-stream", func(context.Context, protocol.TunnelFrame, func(protocol.TunnelFrame) error) {}, func() { close(connected) })
	}()
	select {
	case <-connected:
		cancel()
	case err := <-errCh:
		t.Fatalf("stream ended before connect: %v", err)
	case <-time.After(time.Second):
		t.Fatal("HTTPS/2 stream handshake timeout")
	}
	select {
	case <-errCh:
	case <-time.After(time.Second):
		t.Fatal("stream did not close after cancellation")
	}
}
