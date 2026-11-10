package vmlab

import (
	"errors"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

func TestInstanceLabels(t *testing.T) {
	repo, ctx := testRepository(t)
	request := testCreateRequest()
	request.UserID, request.IPv4 = "u1", "10.77.0.31"
	instanceID := "00000000-0000-4000-8000-000000000031"
	if _, _, err := repo.ReserveInstance(ctx, testInstance(instanceID, request), request); err != nil {
		t.Fatal(err)
	}
	service := &Service{Repository: repo}
	owner := hosts.User{ID: "u1", Role: "member"}

	got, err := service.SetLabel(ctx, owner, instanceID, Label{Group: " k8s ", Note: "control plane"})
	if err != nil || got.Group != "k8s" || got.Note != "control plane" {
		t.Fatalf("SetLabel=%+v err=%v", got, err)
	}
	items, err := service.ListInstances(ctx, owner)
	if err != nil || len(items) != 1 || items[0].Group != "k8s" || items[0].Note != "control plane" {
		t.Fatalf("ListInstances=%+v err=%v", items, err)
	}
	if _, err := service.SetLabel(ctx, owner, instanceID, Label{Group: "web"}); err != nil {
		t.Fatal(err)
	}
	if items, _ = service.ListInstances(ctx, owner); items[0].Group != "web" || items[0].Note != "" {
		t.Fatalf("relabel: %+v", items[0])
	}
	if _, err := service.SetLabel(ctx, owner, instanceID, Label{}); err != nil {
		t.Fatal(err)
	}
	if items, _ = service.ListInstances(ctx, owner); items[0].Group != "" {
		t.Fatalf("cleared: %+v", items[0])
	}

	if _, err := service.SetLabel(ctx, hosts.User{ID: "u2", Role: "member"}, instanceID, Label{Group: "x"}); !errors.Is(err, hosts.ErrDenied) {
		t.Fatalf("another user: %v", err)
	}
	if _, err := service.SetLabel(ctx, hosts.User{ID: "admin", Role: "admin"}, instanceID, Label{Group: "ops"}); err != nil {
		t.Fatalf("admin: %v", err)
	}
	for _, bad := range []Label{{Group: strings.Repeat("g", 41)}, {Group: "a\nb"}, {Note: strings.Repeat("n", 501)}} {
		if _, err := service.SetLabel(ctx, owner, instanceID, bad); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("label %q/%d: %v", bad.Group, len(bad.Note), err)
		}
	}
	if _, err := service.SetLabel(ctx, owner, "00000000-0000-4000-8000-000000000099", Label{Group: "x"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing VM: %v", err)
	}
}
