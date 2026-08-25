package host

import (
	"context"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

type fakeRepository struct{ items []hosts.Host }

func (f fakeRepository) List(context.Context, hosts.User) ([]hosts.Host, error) { return f.items, nil }
func (f fakeRepository) Get(context.Context, hosts.User, string) (hosts.Host, error) {
	return f.items[0], nil
}

func TestHostServiceUsesRepositorySeam(t *testing.T) {
	want := []hosts.Host{{ID: "host-1", Name: "A", Address: "192.0.2.1", Enabled: true}}
	service := NewHostService(fakeRepository{items: want})
	got, err := service.List(context.Background(), hosts.User{ID: "admin", Role: "admin"})
	if err != nil || len(got) != 1 || got[0].ID != "host-1" {
		t.Fatalf("got=%+v err=%v", got, err)
	}
}
