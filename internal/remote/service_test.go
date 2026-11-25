package remote

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent"
	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

type serviceTransport struct{ online bool }

func (t serviceTransport) Online(string) bool { return t.online }

func TestRemoteDesktopStatusIsBackendTruth(t *testing.T) {
	service := NewRemoteDesktopService(NewDesktopTestHosts(), serviceAgentReader{record: agent.Record{AgentID: "agent-1", Status: "online", LastHeartbeat: time.Now().UTC(), Identity: protocol.Identity{RemoteDesktop: protocol.RemoteDesktop{Supported: true, PreferredProtocol: "vnc", AvailableProtocols: []string{"vnc"}, VNC: &protocol.DesktopProtocolCapability{Supported: true, Enabled: true, ServiceRunning: true, Listener: true, Installed: true, Running: true, Port: 5900, Provider: "vnc"}}}}})
	service.SetTransportStatus(serviceTransport{online: true})
	status, err := service.Status(context.Background(), hosts.User{ID: "member", Role: "member"}, "host", DesktopTarget{Mode: TargetLocal})
	if err != nil || !status.DesktopReady || status.ReasonCode != ReasonDesktopReady || status.Target.Host != "127.0.0.1" || status.Target.Port != 5900 {
		t.Fatalf("status=%+v err=%v", status, err)
	}
	lan, err := service.Status(context.Background(), hosts.User{ID: "member", Role: "member"}, "host", DesktopTarget{Mode: TargetLAN, Host: "10.0.0.8", Port: 5900})
	if err != nil || !lan.DesktopReady || lan.Target.Mode != TargetLAN {
		t.Fatalf("LAN status=%+v err=%v", lan, err)
	}
}

func TestRemoteDesktopLANTargetMustBelongToAuthorizedHost(t *testing.T) {
	hostsResolver := desktopAddressHosts{host: hosts.Host{ID: "host", Address: "192.168.64.125", ConnectionMode: "agent", Enabled: true}}
	service := NewRemoteDesktopService(hostsResolver, serviceAgentReader{record: agent.Record{
		AgentID: "agent-1",
		Status:  "online",
		Identity: protocol.Identity{
			IPs:           []protocol.NetworkAddress{{Interface: "eth0", Address: "10.0.0.8"}},
			RemoteDesktop: protocol.RemoteDesktop{Supported: true, PreferredProtocol: "vnc", AvailableProtocols: []string{"vnc"}, VNC: &protocol.DesktopProtocolCapability{Supported: true, Enabled: true, ServiceRunning: true, Listener: true, Installed: true, Running: true, Port: 5900, Provider: "vnc"}},
		},
	}})
	service.SetTransportStatus(serviceTransport{online: true})
	user := hosts.User{ID: "member", Role: "member"}

	allowed, err := service.Status(context.Background(), user, "host", DesktopTarget{Mode: TargetLAN, Host: "10.0.0.8", Port: 5900})
	if err != nil || !allowed.DesktopReady || allowed.Target.Host != "10.0.0.8" {
		t.Fatalf("authorized host target status=%+v err=%v", allowed, err)
	}
	created, err := service.ConnectAsWithTarget(context.Background(), user, "host", ProtocolVNC, Credential{}, DesktopTarget{Mode: TargetLAN, Host: "10.0.0.8", Port: 5900})
	if err != nil || created.Target != "10.0.0.8:5900" {
		t.Fatalf("authorized host connect session=%+v err=%v", created, err)
	}

	status, err := service.Status(context.Background(), user, "host", DesktopTarget{Mode: TargetLAN, Host: "10.0.0.9", Port: 5900})
	if err != nil || status.DesktopReady || status.ReasonCode != ReasonTargetInvalid {
		t.Fatalf("unrelated private target status=%+v err=%v", status, err)
	}

	if _, err := service.ConnectAsWithTarget(context.Background(), user, "host", ProtocolVNC, Credential{}, DesktopTarget{Mode: TargetLAN, Host: "10.0.0.9", Port: 5900}); err != ErrInvalidTarget {
		t.Fatalf("unrelated private target connect error=%v, want ErrInvalidTarget", err)
	}
}

func TestRemoteDesktopStatusUsesRDPDefaultWhenPortIsImplicit(t *testing.T) {
	service := NewRemoteDesktopService(NewDesktopTestHosts(), serviceAgentReader{record: agent.Record{AgentID: "agent-rdp", Status: "online", LastHeartbeat: time.Now().UTC(), Identity: protocol.Identity{RemoteDesktop: protocol.RemoteDesktop{Supported: true, PreferredProtocol: "rdp", AvailableProtocols: []string{"rdp"}, RDP: &protocol.DesktopProtocolCapability{Supported: true, Enabled: true, ServiceRunning: true, Listener: true, Installed: true, Running: true, Port: 3389, Provider: "rdp"}}}}})
	service.SetTransportStatus(serviceTransport{online: true})
	status, err := service.Status(context.Background(), hosts.User{ID: "member", Role: "member"}, "host", DesktopTarget{Mode: TargetLocal})
	if err != nil || !status.DesktopReady || status.RecommendedProtocol != ProtocolRDP || status.Target.Port != 3389 {
		t.Fatalf("RDP default status=%+v err=%v", status, err)
	}
}

func TestRemoteDesktopStatusOfflineIsActionable(t *testing.T) {
	service := NewRemoteDesktopService(NewDesktopTestHosts(), serviceAgentReader{record: agent.Record{AgentID: "agent-1", Status: "offline"}})
	status, err := service.Status(context.Background(), hosts.User{ID: "member", Role: "member"}, "host", DesktopTarget{Mode: TargetLocal})
	if err != nil || status.DesktopReady || status.ReasonCode != ReasonAgentOffline {
		t.Fatalf("offline status=%+v err=%v", status, err)
	}
}

func TestRemoteDesktopStatusRejectsUnsafeTargetBeforeAgentLookup(t *testing.T) {
	service := NewRemoteDesktopService(NewDesktopTestHosts(), serviceAgentReader{record: agent.Record{AgentID: "agent-1", Status: "offline"}})
	status, err := service.Status(context.Background(), hosts.User{ID: "member", Role: "member"}, "host", DesktopTarget{Mode: TargetLAN, Host: "127.0.0.1", Port: 5900})
	if err != nil || status.DesktopReady || status.ReasonCode != ReasonTargetInvalid || status.State != "blocked" {
		t.Fatalf("unsafe target status=%+v err=%v", status, err)
	}
	if _, err := service.ConnectAsWithTarget(context.Background(), hosts.User{ID: "member", Role: "member"}, "host", ProtocolVNC, Credential{}, DesktopTarget{Mode: TargetLAN, Host: "10.0.0.8", Port: 5900}); err != ErrUnavailable {
		t.Fatalf("offline LAN connection error=%v, want ErrUnavailable", err)
	}
	if _, err := service.ConnectAsWithTarget(context.Background(), hosts.User{ID: "member", Role: "member"}, "host", ProtocolVNC, Credential{}, DesktopTarget{Mode: TargetLAN, Host: "127.0.0.1", Port: 5900}); err != ErrInvalidTarget {
		t.Fatalf("unsafe LAN connection error=%v, want ErrInvalidTarget", err)
	}
}

type serviceAgentReader struct{ record agent.Record }

func (r serviceAgentReader) ByHost(context.Context, string) (agent.Record, error) {
	return r.record, nil
}

func TestRemoteDesktopServiceUsesAgentCapabilityAndHostAuthorization(t *testing.T) {
	hostsResolver := NewDesktopTestHosts()
	service := NewRemoteDesktopService(hostsResolver, serviceAgentReader{record: agent.Record{Status: "online", Identity: protocol.Identity{RemoteDesktop: protocol.RemoteDesktop{Supported: true, PreferredProtocol: "vnc", AvailableProtocols: []string{"vnc"}}}}})
	capability, err := service.Capability(context.Background(), hosts.User{ID: "member", Role: "member"}, "host")
	if err != nil || capability.PreferredProtocol != ProtocolVNC || len(capability.AvailableProtocols) != 1 {
		t.Fatalf("capability=%#v err=%v", capability, err)
	}
	if _, err := service.ConnectAs(context.Background(), hosts.User{ID: "member", Role: "member"}, "host", ProtocolRDP, Credential{}); err == nil {
		t.Fatal("unsupported protocol accepted")
	}
}

type desktopTestHosts struct{}

type desktopAddressHosts struct{ host hosts.Host }

func (r desktopAddressHosts) AuthorizeHost(hosts.User, string) (hosts.Host, error) {
	return r.host, nil
}

func NewDesktopTestHosts() desktopTestHosts { return desktopTestHosts{} }
func (desktopTestHosts) AuthorizeHost(hosts.User, string) (hosts.Host, error) {
	return hosts.Host{ID: "host", Address: "10.0.0.8", ConnectionMode: "agent", Enabled: true}, nil
}

type noAgentReader struct{}

func (noAgentReader) ByHost(context.Context, string) (agent.Record, error) {
	return agent.Record{}, sql.ErrNoRows
}

// A host whose Agent never enrolled has no desktop; that is not a refusal.
func TestDesktopCapabilityWithoutAgentIsUnsupported(t *testing.T) {
	service := NewRemoteDesktopService(NewDesktopTestHosts(), noAgentReader{})
	capability, err := service.Capability(context.Background(), hosts.User{ID: "member", Role: "member"}, "host")
	if err != nil || capability.Supported || capability.Reason == "" {
		t.Fatalf("capability=%+v err=%v", capability, err)
	}
}
