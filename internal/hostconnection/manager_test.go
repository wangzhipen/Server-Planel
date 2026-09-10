package hostconnection

import (
	"errors"
	"testing"
	"time"
)

func TestAgentAndSSHStateCombinesWithoutProbing(t *testing.T) {
	m := New(nil, nil, nil)
	m.ObserveAgent("h1", "a1", true, 11*time.Millisecond, nil)
	got := m.Snapshot("h1")
	if got.Status != Online || got.AgentStatus != Online || got.LatencyMS != 11 {
		t.Fatalf("online snapshot = %+v", got)
	}
	m.recordSSH("h1", 7*time.Millisecond, errors.New("offline"))
	got = m.Snapshot("h1")
	if got.Status != Degraded || got.SSHStatus != Offline || got.AgentStatus != Online {
		t.Fatalf("degraded snapshot = %+v", got)
	}
	m.ObserveAgent("h1", "a1", false, 0, errors.New("closed"))
	got = m.Snapshot("h1")
	if got.Status != Offline || got.AgentStatus != Offline {
		t.Fatalf("offline snapshot = %+v", got)
	}
}

func TestSnapshotsAreSecretFreeAndCopyOut(t *testing.T) {
	m := New(nil, nil, nil)
	m.ObserveAgent("h1", "a1", true, 0, nil)
	items := m.Snapshots()
	if len(items) != 1 || items[0].AgentID != "a1" {
		t.Fatalf("snapshots = %+v", items)
	}
	items[0].AgentID = "changed"
	if m.Snapshot("h1").AgentID != "a1" {
		t.Fatal("snapshot mutation leaked into manager")
	}
}
