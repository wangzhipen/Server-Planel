package panelhost

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

type fakeHosts map[string]hosts.Host

func (f fakeHosts) Create(_ context.Context, host hosts.Host) (hosts.Host, error) {
	host.ID = "host-created"
	f[host.ID] = host
	return host, nil
}

func (f fakeHosts) Get(id string) (hosts.Host, error) {
	if host, ok := f[id]; ok {
		return host, nil
	}
	return hosts.Host{}, errors.New("not found")
}

type fakeAgents struct {
	has    bool
	issued int
}

func (f *fakeAgents) ByHost(context.Context, string) (agent.Record, error) {
	if f.has {
		return agent.Record{}, nil
	}
	return agent.Record{}, errors.New("none")
}

func (f *fakeAgents) Issue(context.Context, hosts.Host, time.Duration) (agent.Record, string, string, error) {
	f.issued++
	f.has = true
	return agent.Record{}, "agent-id-1", "token-1", nil
}

// A panel restored on a new server gives its own machine's Agent a new
// identity once, and otherwise leaves a registered Agent alone.
func TestEnsureReissuesAfterRestore(t *testing.T) {
	dir := t.TempDir()
	local := filepath.Join(dir, "local-agent")
	manager, agents := fakeHosts{}, &fakeAgents{}
	ensure := func() {
		t.Helper()
		if err := Ensure(context.Background(), manager, agents, dir, "http://127.0.0.1:3000"); err != nil {
			t.Fatal(err)
		}
	}
	ensure()
	ensure()
	if agents.issued != 1 {
		t.Fatalf("issued %d times", agents.issued)
	}
	if err := os.WriteFile(filepath.Join(local, "reissue"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	ensure()
	ensure()
	if agents.issued != 2 {
		t.Fatalf("issued %d times after the restore", agents.issued)
	}
	if _, err := os.Stat(filepath.Join(local, "reissue")); err == nil {
		t.Error("the marker is still there")
	}
	body, err := os.ReadFile(filepath.Join(local, "enroll.env"))
	if err != nil || !strings.Contains(string(body), "HOST_ID=host-created\n") {
		t.Errorf("request: %s %v", body, err)
	}
}
