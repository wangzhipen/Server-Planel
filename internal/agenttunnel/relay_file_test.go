package agenttunnel_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent"
	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/agentclient"
	"github.com/dapenginfo/server-panel-v4/internal/agentsession"
	"github.com/dapenginfo/server-panel-v4/internal/agenttunnel"
	"github.com/dapenginfo/server-panel-v4/internal/fileaccess"
	"github.com/gorilla/websocket"
)

type relayAgents struct{}

func (relayAgents) Authenticate(_ context.Context, agentID, _, hostID string) (agent.Record, error) {
	return agent.Record{AgentID: agentID, HostID: hostID, Status: "online"}, nil
}

type relaySessions struct{}

func (relaySessions) CloseAgent(string) {}

// runAgent connects a real Agent file handler for root to the manager.
func runAgent(t *testing.T, server *httptest.Server, manager *agenttunnel.Manager, id, root string) {
	t.Helper()
	endpoint := "ws" + strings.TrimPrefix(server.URL, "http") + "?agentId=" + id + "&hostId=host-" + id
	ws, _, err := websocket.DefaultDialer.Dial(endpoint, http.Header{"Authorization": []string{"Agent credential"}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ws.Close() })
	operations := agentclient.NewOperations(fileaccess.Policy{AllowedRoots: []string{root}})
	var mu sync.Mutex
	send := func(frame protocol.TunnelFrame) error {
		mu.Lock()
		defer mu.Unlock()
		return ws.WriteJSON(frame)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go func() {
		for {
			var frame protocol.TunnelFrame
			if ws.ReadJSON(&frame) != nil {
				return
			}
			operations.Dispatch(ctx, frame, send)
		}
	}()
	for deadline := time.Now().Add(2 * time.Second); !manager.Online(id) && time.Now().Before(deadline); {
		time.Sleep(time.Millisecond)
	}
}

func openTransfer(t *testing.T, manager *agenttunnel.Manager, session, agentID string) *agenttunnel.Channel {
	t.Helper()
	channel, err := manager.Open(agentsession.Session{ID: session, UserID: "u", HostID: "host-" + agentID, AgentID: agentID, Purpose: agentsession.Transfer})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if frame, err := channel.Receive(ctx); err != nil || frame.Type != "opened" {
		t.Fatalf("opened=%#v err=%v", frame, err)
	}
	return channel
}

type relayFixture struct {
	source, destination  *agenttunnel.Channel
	sourceRoot, destRoot string
	data                 []byte
	sum                  string
}

func newRelayFixture(t *testing.T, size int) *relayFixture {
	manager := agenttunnel.New(relayAgents{}, relaySessions{})
	server := httptest.NewServer(manager)
	t.Cleanup(server.Close)
	f := &relayFixture{sourceRoot: t.TempDir(), destRoot: t.TempDir(), data: make([]byte, size)}
	_, _ = rand.Read(f.data)
	digest := sha256.Sum256(f.data)
	f.sum = hex.EncodeToString(digest[:])
	if err := os.WriteFile(filepath.Join(f.sourceRoot, "data.bin"), f.data, 0o644); err != nil {
		t.Fatal(err)
	}
	runAgent(t, server, manager, "src", f.sourceRoot)
	runAgent(t, server, manager, "dst", f.destRoot)
	f.source = openTransfer(t, manager, "s1", "src")
	f.destination = openTransfer(t, manager, "d1", "dst")
	return f
}

func (f *relayFixture) relay(t *testing.T, offset int64) (int64, string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return agenttunnel.RelayFileResult(ctx, f.source, f.destination, filepath.Join(f.sourceRoot, "data.bin"), filepath.Join(f.destRoot, "copy.bin"), int64(len(f.data)), "", offset, nil, nil)
}

// B4-03/B4-06: a file larger than one segment copies with several chunks in
// flight and lands only under its real name.
func TestRelayCopiesAcrossSegments(t *testing.T) {
	f := newRelayFixture(t, 9<<20+12345)
	copied, sum, err := f.relay(t, 0)
	if err != nil {
		t.Fatal(err)
	}
	if copied != int64(len(f.data)) || sum != f.sum {
		t.Fatalf("copied %d sum %s, want %d %s", copied, sum, len(f.data), f.sum)
	}
	got, _ := os.ReadFile(filepath.Join(f.destRoot, "copy.bin"))
	if !bytes.Equal(got, f.data) {
		t.Fatal("content differs")
	}
	entries, _ := os.ReadDir(f.destRoot)
	if len(entries) != 1 {
		t.Fatalf("destination holds %d entries, want only the copy", len(entries))
	}
}

// B4-05: a resume continues from what the destination already holds, even
// when the saved progress says 0.
func TestRelayResumesFromTheDestinationsHiddenFile(t *testing.T) {
	f := newRelayFixture(t, 3<<20)
	hidden := filepath.Join(f.destRoot, ".copy.bin.sp-upload")
	if err := os.WriteFile(hidden, f.data[:983040], 0o600); err != nil {
		t.Fatal(err)
	}
	copied, sum, err := f.relay(t, 0)
	if err != nil {
		t.Fatal(err)
	}
	if copied != int64(len(f.data)) || sum != f.sum {
		t.Fatalf("copied %d sum %s", copied, sum)
	}
}

// B4-04: the destination's own reason reaches the caller.
func TestRelayReportsWhyTheDestinationRefused(t *testing.T) {
	f := newRelayFixture(t, 1000)
	if err := os.WriteFile(filepath.Join(f.destRoot, "copy.bin"), []byte("theirs"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, _, err := f.relay(t, 0)
	if err == nil || !strings.Contains(err.Error(), "upload target already exists") {
		t.Fatalf("err = %v", err)
	}
}
