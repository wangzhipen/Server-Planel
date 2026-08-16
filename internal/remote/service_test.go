package remote

import (
	"context"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/agent"
	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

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

func NewDesktopTestHosts() desktopTestHosts { return desktopTestHosts{} }
func (desktopTestHosts) AuthorizeHost(hosts.User, string) (hosts.Host, error) {
	return hosts.Host{ID: "host", ConnectionMode: "agent", Enabled: true}, nil
}
