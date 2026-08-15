package agentclient

import (
	"context"
	"testing"
	"time"
)

func TestTunnelSupervisorRejectsInvalidConfig(t *testing.T) {
	supervisor := NewTunnelSupervisor(Config{}, nil)
	supervisor.Start(context.Background())
	deadline := time.Now().Add(time.Second)
	for supervisor.Status() != TunnelAuthenticationFail && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if supervisor.Status() != TunnelAuthenticationFail {
		t.Fatalf("status = %s, want %s", supervisor.Status(), TunnelAuthenticationFail)
	}
	supervisor.Stop()
}

