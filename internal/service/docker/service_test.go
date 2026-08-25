package docker

import (
	"context"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	core "github.com/dapenginfo/server-panel-v4/internal/docker"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

type fakeController struct {
	validated bool
	refreshed bool
	acted     bool
}

func (f *fakeController) ValidateRequest(protocol.DockerRequest) error {
	f.validated = true
	return nil
}

func (f *fakeController) Execute(context.Context, hosts.User, string, protocol.DockerRequest) (protocol.DockerResponse, error) {
	f.acted = true
	return protocol.DockerResponse{Success: true, Output: "ok"}, nil
}

func (f *fakeController) Refresh(context.Context, hosts.User, string) (core.Snapshot, error) {
	f.refreshed = true
	return core.Snapshot{Host: core.Host{Status: "running", Running: true}}, nil
}

type fakeAccess struct{}

func (fakeAccess) AuthorizeHost(hosts.User, string) (hosts.Host, error) {
	return hosts.Host{ID: "host-1", Enabled: true}, nil
}

func TestServiceKeepsAuthorizationAndControllerBehindSmallInterface(t *testing.T) {
	controller := &fakeController{}
	service := NewService(controller, fakeAccess{})

	if _, err := service.Snapshot(context.Background(), hosts.User{ID: "u1"}, "host-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Action(context.Background(), hosts.User{ID: "u1"}, "host-1", protocol.DockerRequest{Action: "status"}); err != nil {
		t.Fatal(err)
	}
	if !controller.refreshed || !controller.validated || !controller.acted {
		t.Fatalf("service did not use the controller seam: %+v", controller)
	}
}
